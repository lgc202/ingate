package model

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	randv2 "math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/dataplane/ai/bridge"
	"github.com/lgc202/ingate/internal/dataplane/ai/egress"
	"github.com/lgc202/ingate/internal/dataplane/ai/model/schema/openai"
	"github.com/lgc202/ingate/internal/dataplane/ai/model/translator"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const (
	headerIngateFallback = "X-Ingate-Fallback"
	headerIngateAttempts = "X-Ingate-Attempts"
	maxDrainBodyBytes    = 64 << 10
)

// AccessLogReporter 接收模型访问日志，并统计缺少公网请求标识而无法关联的记录。
type AccessLogReporter interface {
	EnqueueModel(*alsv1.ModelLog)
	SkipMissingIdentity()
}

// Options 配置模型代理的运行依赖与请求体上限。
type Options struct {
	XDS          *snapshot.Client
	Client       *http.Client
	DirectPool   *egress.ManagedPool
	MaxBodyBytes int64
	Logger       *slog.Logger
	Reporter     AccessLogReporter
	RateLimiter  *bridge.Client
}

// Proxy 处理受保护 Unix 入口上的模型请求（chat/completions、responses、messages、models）。
// 一次请求只捕获一份不可变快照，经统一流水线完成校验、鉴权选路、限流判定、故障转移适配与日志记录。
type Proxy struct {
	xds          *snapshot.Client
	client       *http.Client
	directPool   *egress.ManagedPool
	maxBodyBytes int64
	logger       *slog.Logger
	reporter     AccessLogReporter
	rateLimiter  *bridge.Client
	cooldown     *cooldownTracker
	now          func() time.Time
	randInt      func(int) int
}

type requestLog struct {
	entry          snapshot.Entry
	namespace      string
	routeName      string
	consumerName   string
	backendName    string
	requestedModel string
	upstreamModel  string
	statusCode     int
	reason         string
	usage          *translator.TokenUsage
	fallback       bool
	attemptCount   uint32
}

// New 构造模型代理；xDS 客户端生命周期与出口连接池清理由组合根管理。
func New(opts Options) *Proxy {
	return &Proxy{
		xds:          opts.XDS,
		client:       opts.Client,
		directPool:   opts.DirectPool,
		maxBodyBytes: opts.MaxBodyBytes,
		logger:       opts.Logger,
		reporter:     opts.Reporter,
		rateLimiter:  opts.RateLimiter,
		cooldown:     newCooldownTracker(),
		now:          func() time.Time { return time.Now().UTC() },
		randInt:      randv2.IntN,
	}
}

// ServeHTTP 按模型入口路径与 HTTP 方法分派请求（chat/completions、responses、messages、models）。
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case gateway.ModelChatCompletionsPath:
		p.dispatchPost(w, r, translator.OpChatCompletions)
	case gateway.ModelResponsesPath:
		p.dispatchPost(w, r, translator.OpResponses)
	case gateway.ModelMessagesPath:
		p.dispatchPost(w, r, translator.OpMessages)
	case gateway.ModelListPath:
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, translator.OpChatCompletions, http.MethodGet)
			return
		}

		p.serveModels(w, r)
	default:
		WriteError(w, http.StatusNotFound, "MODEL_OPERATION_NOT_FOUND", "model operation is not available at this path")
	}
}

func (p *Proxy) dispatchPost(w http.ResponseWriter, r *http.Request, op translator.Operation) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, op, http.MethodPost)
		return
	}

	p.serveOperation(w, r, op)
}

// serveOperation 管理单次模型推理请求的观测与错误收口，确保即使流式中断也上报最终日志。
func (p *Proxy) serveOperation(w http.ResponseWriter, r *http.Request, op translator.Operation) {
	ctx := r.Context()
	started := time.Now()
	identity, hasIdentity := accesslog.ParseRequestIdentity(r.Header)
	var record requestLog
	completed := false
	defer func() {
		p.finishOperation(ctx, op.PublicPath(), started, hasIdentity, identity, record, completed)
	}()

	if err := p.handleOperation(ctx, w, r, op, p.reporter != nil && hasIdentity, identity.ID, &record); err != nil {
		writeHTTPError(w, op, &record, err)
	}

	completed = true
}

func (p *Proxy) finishOperation(
	ctx context.Context,
	operationPath string,
	started time.Time,
	hasIdentity bool,
	identity accesslog.RequestIdentity,
	record requestLog,
	completed bool,
) {
	if !completed {
		record.reason = egress.InterruptionReason(ctx)
	}

	if p.reporter != nil {
		if !hasIdentity || record.namespace == "" {
			p.reporter.SkipMissingIdentity()
		} else {
			event := &alsv1.ModelLog{
				RequestId:      identity.ID,
				StartTime:      timestamppb.New(identity.StartTime),
				Namespace:      record.namespace,
				RouteName:      record.routeName,
				ConsumerName:   record.consumerName,
				BackendName:    record.backendName,
				RequestedModel: accesslog.Truncate(record.requestedModel, accesslog.MaxModelNameRunes),
				UpstreamModel:  accesslog.Truncate(record.upstreamModel, accesslog.MaxModelNameRunes),
				Interrupted:    !completed,
				Reason:         record.reason,
				Fallback:       record.fallback,
				AttemptCount:   record.attemptCount,
			}
			if record.usage != nil {
				event.InputTokens = record.usage.InputTokens
				event.OutputTokens = record.usage.OutputTokens
			}

			p.reporter.EnqueueModel(event)
		}
	}

	logModelRequest(ctx, p.logger, operationPath, started, record, !completed)
}

// handleOperation 执行协议无关的模型推理主流水线：
// 校验入口与正文 -> 查快照鉴权选路 -> 限流准入 -> 委托 Translator 适配请求与响应 -> 流式写回并回写用量。
func (p *Proxy) handleOperation(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	op translator.Operation,
	reportUsage bool,
	requestID string,
	record *requestLog,
) error {
	// 1. 校验入口头、编码并按上限读取请求体。
	entry, ok := snapshot.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	if !egress.IdentityEncoding(r.Header) {
		return errUnsupportedEncoding
	}

	body, err := readRequestBody(ctx, w, r.Body, p.maxBodyBytes)
	if err != nil {
		return err
	}

	// 2. 捕获不可变快照，解析请求模型并完成调用方鉴权与路由匹配。
	snap, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable
	}

	env, err := translator.ParseRequest(op, body)
	if err != nil {
		return errInvalidArgument
	}

	creds := credentialsForOperation(r.Header, op == translator.OpMessages)
	now := p.now()
	resolution, err := snap.ResolveModel(entry, env.Model, creds, now)
	if err != nil {
		if errors.Is(err, snapshot.ErrModelBackendUnavailable) {
			record.routeName = resolution.RouteName
			record.consumerName = resolution.ConsumerName
			record.requestedModel = env.Model
		}

		return resolveError(err)
	}

	record.routeName = resolution.RouteName
	record.consumerName = resolution.ConsumerName
	record.requestedModel = env.Model

	compatible := compatibleTargets(op, resolution.Targets)
	if len(compatible) == 0 {
		return errUnsupportedOperation
	}

	// 3. 按路由与调用方限流/配额规则及 FinOps 预算策略执行两阶段原子准入与 Token 预扣。
	hasTokenLimit := resolution.RateLimit.HasTokenRules()
	_, hasBudget := snap.LookupBudgetPolicy(resolution.RateLimit.Namespace, resolution.ConsumerName)
	trackPolicy := hasTokenLimit || hasBudget
	leaseID := cmp.Or(requestID, randomEventID())
	var tokenReserve int64
	if hasTokenLimit {
		tokenReserve = estimateReserveTokens(len(body))
	}

	admittedAt, reservedTokens, err := p.checkRateLimit(ctx, resolution.RateLimit, hasBudget, tokenReserve, leaseID)
	if err != nil {
		return err
	}

	// 无论上游失败还是客户端中途 RST 断连，均以 context.WithoutCancel 幂等结算预扣租约与 FinOps 账本。
	var (
		upstreamSucceeded bool
		outputCounter     *countingReader
		usageFn           func() *translator.TokenUsage
		providerName      string
	)
	if trackPolicy {
		defer func() {
			if usageFn != nil && record.usage == nil {
				record.usage = usageFn()
			}

			var (
				actual       int64
				inputTokens  int64
				outputTokens int64
			)
			if upstreamSucceeded {
				if record.usage != nil && record.usage.Total() > 0 {
					actual = record.usage.Total()
					if record.usage.InputTokens != nil {
						inputTokens = int64(*record.usage.InputTokens)
					}

					if record.usage.OutputTokens != nil {
						outputTokens = int64(*record.usage.OutputTokens)
					}
				} else {
					var streamedBytes int64
					if outputCounter != nil {
						streamedBytes = outputCounter.n
					}

					actual = max(int64(len(body))/3+streamedBytes/4, 1)
					inputTokens = max(int64(len(body))/3, 1)
					outputTokens = max(streamedBytes/4, 0)
				}
			}

			p.reconcileTokenUsage(ctx, leaseID, admittedAt, actual, reservedTokens, inputTokens, outputTokens, providerName, record.upstreamModel, resolution)
		}()
	}

	// 4. 按优先级与权重排序候选上游，并在首字节发回前对 429/5xx/网络故障自动切换。
	result, err := p.forwardWithFallback(ctx, r.Header, op, env, resolution, compatible, trackPolicy, now, record)
	if err != nil {
		return err
	}

	upstream := result.response
	providerName = string(result.backend.Provider)
	record.backendName = result.backend.Name
	record.upstreamModel = result.upstreamModel
	record.statusCode = upstream.StatusCode
	record.attemptCount = result.attempts
	record.fallback = result.fallback
	upstreamSucceeded = upstream.StatusCode >= http.StatusOK && upstream.StatusCode < http.StatusMultipleChoices

	if trackPolicy {
		outputCounter = &countingReader{ReadCloser: upstream.Body}
		upstream.Body = outputCounter
	}

	// 5. 经 Translator 包装响应流/提取用量并写回下游；启用 Token 配额或 FinOps 预算时无论 ALS 开关均回写用量。
	trackUsage := reportUsage || trackPolicy || p.logger.Enabled(ctx, slog.LevelDebug)
	usageFn, err = result.translator.WrapResponse(upstream, translator.ResponseParams{
		RequestedModel: record.requestedModel,
		State:          result.spec.State,
		TrackUsage:     trackUsage,
	})
	if err != nil {
		_ = upstream.Body.Close()
		if errors.Is(err, translator.ErrUpstreamResponse) {
			return errForwardFailed
		}

		return errInternal
	}

	if usageFn != nil && !trackPolicy {
		defer func() {
			record.usage = usageFn()
		}()
	}

	upstream.Header.Del(headerIngateFallback)
	upstream.Header.Del(headerIngateAttempts)
	if result.fallback {
		w.Header().Set(headerIngateFallback, "true")
		if result.attempts > 1 {
			w.Header().Set(headerIngateAttempts, strconv.FormatUint(uint64(result.attempts), 10))
		}
	}

	if err := egress.WriteUpstreamResponse(ctx, w, upstream, p.logger); err != nil {
		panic(http.ErrAbortHandler)
	}

	return nil
}

func (p *Proxy) serveModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	started := time.Now()
	w.Header().Set("Cache-Control", "private, no-store")

	var record requestLog
	completed := false
	defer func() {
		if !completed {
			record.reason = egress.InterruptionReason(ctx)
		}

		logModelRequest(ctx, p.logger, gateway.ModelListPath, started, record, !completed)
	}()

	if err := p.handleModels(w, r, &record); err != nil {
		writeHTTPError(w, translator.OpChatCompletions, &record, err)
	}

	completed = true
}

func (p *Proxy) handleModels(w http.ResponseWriter, r *http.Request, record *requestLog) error {
	entry, ok := snapshot.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	snap, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable
	}

	models, err := snap.ListModels(entry, credentialsForOperation(r.Header, true), time.Now().UTC())
	if err != nil {
		return resolveError(err)
	}

	result := openai.ModelList{Object: "list", Data: make([]openai.ModelItem, 0, len(models))}
	for _, m := range models {
		result.Data = append(result.Data, openai.ModelItem{
			ID:      m.ID,
			Object:  "model",
			Created: m.CreatedAt,
			OwnedBy: "ingate",
		})
	}

	record.statusCode = http.StatusOK
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(result); err != nil {
		panic(http.ErrAbortHandler)
	}

	return nil
}
