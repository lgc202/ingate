package model

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/httpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/model/translator"
	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

var (
	errInvalidEntry         = &httpError{status: http.StatusBadRequest, reason: "INVALID_MODEL_ENTRY", message: "invalid model entry"}
	errUnsupportedEncoding  = &httpError{status: http.StatusUnsupportedMediaType, reason: "MODEL_ENCODING_UNSUPPORTED", message: "compressed model requests are not supported"}
	errRequestTooLarge      = &httpError{status: http.StatusRequestEntityTooLarge, reason: "MODEL_REQUEST_TOO_LARGE", message: "model request body is too large"}
	errRequestReadFailed    = &httpError{status: http.StatusBadRequest, reason: "MODEL_REQUEST_READ_FAILED", message: "cannot read model request body"}
	errInvalidArgument      = &httpError{status: http.StatusBadRequest, reason: "MODEL_INVALID_ARGUMENT", message: "invalid model request"}
	errUnsupportedOperation = &httpError{status: http.StatusBadRequest, reason: "MODEL_OPERATION_UNSUPPORTED", message: "model backend schema does not support this operation"}
	errUnauthorized         = &httpError{status: http.StatusUnauthorized, reason: "MODEL_UNAUTHORIZED", message: "invalid or expired API key"}
	errForbidden            = &httpError{status: http.StatusForbidden, reason: "MODEL_FORBIDDEN", message: "API key is not authorized for this model"}
	errModelNotFound        = &httpError{status: http.StatusNotFound, reason: "MODEL_NOT_FOUND", message: "model is not available at this entry"}
	errUnavailable          = &httpError{status: http.StatusServiceUnavailable, reason: "MODEL_UNAVAILABLE", message: "model service is unavailable"}
	errRateLimitUnavailable = &httpError{status: http.StatusServiceUnavailable, reason: "RATE_LIMIT_UNAVAILABLE", message: "rate limit service is unavailable"}
	errForwardFailed        = &httpError{status: http.StatusBadGateway, reason: "MODEL_FORWARD_FAILED", message: "model forwarding failed"}
	errCanceled             = &httpError{status: httpproxy.StatusClientClosedRequest, reason: "REQUEST_CANCELED", message: "request was canceled"}
	errDeadlineExceeded     = &httpError{status: http.StatusGatewayTimeout, reason: "DEADLINE_EXCEEDED", message: "request deadline exceeded"}
	errInternal             = &httpError{status: http.StatusInternalServerError, reason: "INTERNAL_SERVER_ERROR", message: "internal server error"}
)

// AccessLogReporter 接收模型访问日志，并统计缺少公网请求标识而无法关联的记录。
type AccessLogReporter interface {
	EnqueueModel(*alsv1.ModelLog)
	SkipMissingIdentity()
}

// Options 配置模型代理的运行依赖与请求体上限。
type Options struct {
	XDS          *xds.Client
	Client       *http.Client
	MaxBodyBytes int64
	Logger       *slog.Logger
	Reporter     AccessLogReporter
	RateLimiter  *ratelimit.Client
}

// Proxy 处理受保护 Unix 入口上的模型请求（chat/completions、responses、messages、models）。
// 一次请求只捕获一份不可变快照，经统一流水线完成校验、鉴权选路、限流判定、协议适配与日志记录。
type Proxy struct {
	xds          *xds.Client
	client       *http.Client
	maxBodyBytes int64
	logger       *slog.Logger
	reporter     AccessLogReporter
	rateLimiter  *ratelimit.Client
}

type httpError struct {
	status     int
	reason     string
	code       string
	message    string
	retryAfter string
}

type requestLog struct {
	entry          aidataplane.Entry
	namespace      string
	routeName      string
	consumerName   string
	backendName    string
	requestedModel string
	upstreamModel  string
	statusCode     int
	reason         string
	usage          *translator.TokenUsage
}

// New 构造模型代理；xDS 客户端生命周期与出口连接池清理由组合根管理。
func New(opts Options) *Proxy {
	return &Proxy{
		xds:          opts.XDS,
		client:       opts.Client,
		maxBodyBytes: opts.MaxBodyBytes,
		logger:       opts.Logger,
		reporter:     opts.Reporter,
		rateLimiter:  opts.RateLimiter,
	}
}

// ServeHTTP 按模型入口路径与 HTTP 方法分派请求（chat/completions、responses、messages、models）。
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case aidataplane.ModelChatCompletionsPath:
		p.dispatchPost(w, r, translator.OpChatCompletions)
	case aidataplane.ModelResponsesPath:
		p.dispatchPost(w, r, translator.OpResponses)
	case aidataplane.ModelMessagesPath:
		p.dispatchPost(w, r, translator.OpMessages)
	case aidataplane.ModelListPath:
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
		record.reason = httpproxy.InterruptionReason(ctx)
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
	entry, ok := aidataplane.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	if !httpproxy.IdentityEncoding(r.Header) {
		return errUnsupportedEncoding
	}

	body, err := readRequestBody(ctx, w, r.Body, p.maxBodyBytes)
	if err != nil {
		return err
	}

	// 2. 捕获不可变快照，解析请求模型并完成调用方鉴权与路由匹配。
	snapshot, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable
	}

	env, err := translator.ParseRequest(op, body)
	if err != nil {
		return errInvalidArgument
	}

	creds := credentialsForOperation(r.Header, op == translator.OpMessages)
	backend, err := snapshot.ResolveModel(entry, env.Model, creds, time.Now().UTC())
	if err != nil {
		if errors.Is(err, xds.ErrModelBackendUnavailable) {
			record.routeName = backend.RouteName
			record.consumerName = backend.ConsumerName
			record.requestedModel = env.Model
		}

		return resolveError(err)
	}

	record.routeName = backend.RouteName
	record.consumerName = backend.ConsumerName
	record.backendName = backend.Name
	record.requestedModel = env.Model
	record.upstreamModel = cmp.Or(backend.ModelNameOverride, env.Model)

	tr, ok := translator.Lookup(op, backend.Schema.Name)
	if !ok {
		return errUnsupportedOperation
	}

	// 3. 按路由与调用方限流/配额规则执行准入判定。
	admittedAt, err := p.checkRateLimit(ctx, backend)
	if err != nil {
		return err
	}

	hasTokenLimit := backend.RateLimit.HasTokenRules()

	// 4. 经 Translator 适配出站请求并通过受限 Envoy UDS 出口转发。
	spec, err := tr.PrepareRequest(translator.RequestParams{
		Envelope:          env,
		ClientHeaders:     r.Header,
		UpstreamModel:     record.upstreamModel,
		ModelOverride:     backend.ModelNameOverride,
		EnsureStreamUsage: hasTokenLimit,
	})
	if err != nil {
		if errors.Is(err, translator.ErrInvalidRequest) {
			return errInvalidArgument
		}

		return errInternal
	}

	outbound, err := newOutboundRequest(ctx, backend, spec)
	if err != nil {
		return errUnavailable
	}

	upstream, err := p.client.Do(outbound)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return errCanceled
		case errors.Is(err, context.DeadlineExceeded):
			return errDeadlineExceeded
		default:
			return errForwardFailed
		}
	}

	// 5. 经 Translator 包装响应流/提取用量并写回下游；启用 Token 配额时无论 ALS 开关均回写用量。
	record.statusCode = upstream.StatusCode
	trackUsage := reportUsage || hasTokenLimit || p.logger.Enabled(ctx, slog.LevelDebug)
	usageFn, err := tr.WrapResponse(upstream, translator.ResponseParams{
		RequestedModel: record.requestedModel,
		State:          spec.State,
		TrackUsage:     trackUsage,
	})
	if err != nil {
		if errors.Is(err, translator.ErrUpstreamResponse) {
			return errForwardFailed
		}

		return errInternal
	}

	if usageFn != nil || hasTokenLimit {
		defer func() {
			if usageFn != nil {
				record.usage = usageFn()
			}

			if hasTokenLimit && upstream.StatusCode >= http.StatusOK && upstream.StatusCode < http.StatusMultipleChoices {
				p.recordTokenUsage(ctx, requestID, admittedAt, backend, record.usage)
			}
		}()
	}

	if err := httpproxy.WriteUpstreamResponse(ctx, w, upstream, p.logger); err != nil {
		panic(http.ErrAbortHandler)
	}

	return nil
}

func (p *Proxy) checkRateLimit(ctx context.Context, backend xds.ModelBackend) (time.Time, error) {
	if !backend.RateLimit.HasRules(true) {
		return time.Time{}, nil
	}

	if p.rateLimiter == nil {
		failClosed := backend.RateLimit.FailClosed(true)
		p.logger.WarnContext(ctx, "rate limit policy client is not configured",
			"namespace", backend.RateLimit.Namespace, "route", backend.RateLimit.RouteName, "fail_closed", failClosed)
		if failClosed {
			return time.Time{}, errRateLimitUnavailable
		}

		return time.Now().UTC(), nil
	}

	decision := p.rateLimiter.Check(ctx, ratelimit.ScopeModelRoute, backend.RateLimit)
	if decision.Err != nil {
		if errors.Is(decision.Err, context.DeadlineExceeded) {
			return time.Time{}, errDeadlineExceeded
		}

		return time.Time{}, errCanceled
	}

	if decision.Unavailable {
		return time.Time{}, errRateLimitUnavailable
	}

	if decision.Allowed {
		return decision.AdmittedAt, nil
	}

	return time.Time{}, &httpError{
		status:     http.StatusTooManyRequests,
		reason:     "RATE_LIMIT_EXCEEDED",
		code:       "rate_limit_exceeded",
		message:    "rate limit exceeded",
		retryAfter: ratelimit.RetryAfterHeader(decision.RetryAfter),
	}
}

func (p *Proxy) recordTokenUsage(
	ctx context.Context,
	requestID string,
	admittedAt time.Time,
	backend xds.ModelBackend,
	usage *translator.TokenUsage,
) {
	if usage == nil {
		p.logger.WarnContext(ctx, "model token usage unknown",
			"reason", "usage_unknown",
			"route", backend.RouteName,
			"consumer", backend.ConsumerName,
		)

		return
	}

	total := usage.Total()
	if total <= 0 {
		return
	}

	if p.rateLimiter == nil {
		return
	}

	eventID := requestID
	if eventID == "" {
		eventID = randomEventID()
	}

	p.rateLimiter.RecordTokens(ctx, eventID, admittedAt, total, backend.RateLimit)
}

func (p *Proxy) serveModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	started := time.Now()
	w.Header().Set("Cache-Control", "private, no-store")

	var record requestLog
	completed := false
	defer func() {
		if !completed {
			record.reason = httpproxy.InterruptionReason(ctx)
		}

		logModelRequest(ctx, p.logger, aidataplane.ModelListPath, started, record, !completed)
	}()

	if err := p.handleModels(w, r, &record); err != nil {
		writeHTTPError(w, translator.OpChatCompletions, &record, err)
	}

	completed = true
}

func (p *Proxy) handleModels(w http.ResponseWriter, r *http.Request, record *requestLog) error {
	entry, ok := aidataplane.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	snapshot, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable
	}

	models, err := snapshot.ListModels(entry, credentialsForOperation(r.Header, true), time.Now().UTC())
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

func (e *httpError) Error() string {
	return e.reason + ": " + e.message
}

func randomEventID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])

	return hex.EncodeToString(raw[:])
}

func readRequestBody(ctx context.Context, w http.ResponseWriter, body io.ReadCloser, limit int64) ([]byte, error) {
	data, err := httpproxy.ReadRequestBody(ctx, w, body, limit)
	if err == nil {
		return data, nil
	}

	switch {
	case errors.Is(err, httpproxy.ErrRequestTooLarge):
		return nil, errRequestTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		return nil, errDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return nil, errCanceled
	default:
		return nil, errRequestReadFailed
	}
}

func writeHTTPError(w http.ResponseWriter, op translator.Operation, record *requestLog, err error) {
	he, ok := errors.AsType[*httpError](err)
	if !ok {
		he = errInternal
	}

	record.statusCode = he.status
	record.reason = he.reason
	if he.retryAfter != "" {
		w.Header().Set("Retry-After", he.retryAfter)
	}

	writeOperationError(w, op, he.status, cmp.Or(he.code, he.reason), he.message)
}

func resolveError(err error) error {
	switch {
	case errors.Is(err, xds.ErrConsumerUnauthorized):
		return errUnauthorized
	case errors.Is(err, xds.ErrConsumerForbidden):
		return errForbidden
	case errors.Is(err, xds.ErrModelRouteNotFound):
		return errModelNotFound
	case errors.Is(err, xds.ErrModelBackendUnavailable):
		return errUnavailable
	default:
		return errInternal
	}
}

func newOutboundRequest(
	ctx context.Context,
	backend xds.ModelBackend,
	spec translator.OutboundSpec,
) (*http.Request, error) {
	path, err := url.JoinPath("/", backend.Schema.Prefix, spec.Path)
	if err != nil {
		return nil, fmt.Errorf("build model operation path: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-egress"+path, bytes.NewReader(spec.Body))
	if err != nil {
		return nil, fmt.Errorf("build model request: %w", err)
	}

	// 从零构造出站请求，不继承客户端 URL、认证、分帧、Trailer 或 Envoy 控制 Header。
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(aidataplane.TargetHeader, backend.TargetName)
	req.Header["Accept"] = slices.Clone(spec.Accept)
	req.Header["User-Agent"] = []string{""}
	for name, values := range spec.Headers {
		req.Header[name] = slices.Clone(values)
	}

	backend.ApplyAuthentication(req.Header)

	return req, nil
}

func logModelRequest(
	ctx context.Context,
	logger *slog.Logger,
	operation string,
	start time.Time,
	record requestLog,
	interrupted bool,
) {
	level := slog.LevelDebug
	if record.statusCode >= http.StatusInternalServerError || (interrupted && ctx.Err() == nil) {
		level = slog.LevelError
	}

	if !logger.Enabled(ctx, level) {
		return
	}

	inputTokens, outputTokens := slog.AnyValue(nil), slog.AnyValue(nil)
	if record.usage != nil {
		if record.usage.InputTokens != nil {
			inputTokens = slog.Uint64Value(*record.usage.InputTokens)
		}

		if record.usage.OutputTokens != nil {
			outputTokens = slog.Uint64Value(*record.usage.OutputTokens)
		}
	}

	logger.LogAttrs(ctx, level, "model request",
		slog.String("operation", operation),
		slog.Int("listener_port", int(record.entry.Port)),
		slog.String("entry", record.entry.HostName),
		slog.String("route", record.routeName),
		slog.String("consumer", record.consumerName),
		slog.Int("code", record.statusCode),
		slog.String("reason", record.reason),
		slog.Bool("interrupted", interrupted),
		slog.Float64("latency", time.Since(start).Seconds()),
		slog.Attr{Key: "input_tokens", Value: inputTokens},
		slog.Attr{Key: "output_tokens", Value: outputTokens},
	)
}
