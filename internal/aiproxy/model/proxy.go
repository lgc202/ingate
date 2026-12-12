package model

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const statusClientClosedRequest = 499

var (
	errInvalidEntry        = &httpError{status: http.StatusBadRequest, reason: "INVALID_MODEL_ENTRY", message: "invalid model entry"}
	errUnsupportedEncoding = &httpError{status: http.StatusUnsupportedMediaType, reason: "MODEL_ENCODING_UNSUPPORTED", message: "compressed model requests are not supported"}
	errRequestTooLarge     = &httpError{status: http.StatusRequestEntityTooLarge, reason: "MODEL_REQUEST_TOO_LARGE", message: "model request body is too large"}
	errRequestReadFailed   = &httpError{status: http.StatusBadRequest, reason: "MODEL_REQUEST_READ_FAILED", message: "cannot read model request body"}
	errInvalidArgument     = &httpError{status: http.StatusBadRequest, reason: "MODEL_INVALID_ARGUMENT", message: "invalid model request"}
	errUnauthorized        = &httpError{status: http.StatusUnauthorized, reason: "MODEL_UNAUTHORIZED", message: "invalid or expired API key"}
	errForbidden           = &httpError{status: http.StatusForbidden, reason: "MODEL_FORBIDDEN", message: "API key is not authorized for this model"}
	errModelNotFound       = &httpError{status: http.StatusNotFound, reason: "MODEL_NOT_FOUND", message: "model is not available at this entry"}
	errUnavailable         = &httpError{status: http.StatusServiceUnavailable, reason: "MODEL_UNAVAILABLE", message: "model service is unavailable"}
	errForwardFailed       = &httpError{status: http.StatusBadGateway, reason: "MODEL_FORWARD_FAILED", message: "model forwarding failed"}
	errCanceled            = &httpError{status: statusClientClosedRequest, reason: "REQUEST_CANCELED", message: "request was canceled"}
	errDeadlineExceeded    = &httpError{status: http.StatusGatewayTimeout, reason: "DEADLINE_EXCEEDED", message: "request deadline exceeded"}
	errInternal            = &httpError{status: http.StatusInternalServerError, reason: "INTERNAL_SERVER_ERROR", message: "internal server error"}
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
}

// Proxy 处理受保护 Unix 入口上的 OpenAI 模型请求（chat/completions、responses、models）。
// 一次请求只捕获一份不可变快照，完成校验、鉴权选路、模型改写、流式转发与访问日志记录。
type Proxy struct {
	xds          *xds.Client
	client       *http.Client
	maxBodyBytes int64
	logger       *slog.Logger
	reporter     AccessLogReporter
}

type httpError struct {
	status  int
	reason  string
	message string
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
	usage          *tokenUsage
}

type streamWriter struct {
	response   http.ResponseWriter
	controller *http.ResponseController
}

// New 构造模型代理；xDS 客户端生命周期与出口连接池清理由组合根管理。
func New(opts Options) *Proxy {
	return &Proxy{
		xds:          opts.XDS,
		client:       opts.Client,
		maxBodyBytes: opts.MaxBodyBytes,
		logger:       opts.Logger,
		reporter:     opts.Reporter,
	}
}

// ServeHTTP 按模型入口路径与 HTTP 方法分派请求（chat/completions、responses、models）。
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case aidataplane.ModelChatCompletionsPath:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}

		p.serveOperation(w, r, chatCompletionUsageOp)
	case aidataplane.ModelResponsesPath:
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}

		p.serveOperation(w, r, responsesUsageOp)
	case aidataplane.ModelListPath:
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, http.MethodGet)
			return
		}

		p.serveModels(w, r)
	default:
		WriteError(w, http.StatusNotFound, "MODEL_OPERATION_NOT_FOUND", "model operation is not available at this path")
	}
}

// serveOperation 管理单次模型推理请求的观测与错误收口，确保即使流式中断也上报最终日志。
func (p *Proxy) serveOperation(w http.ResponseWriter, r *http.Request, op usageOperation) {
	ctx := r.Context()
	started := time.Now()
	identity, hasIdentity := accesslog.ParseRequestIdentity(r.Header)
	var record requestLog
	completed := false
	defer func() {
		p.finishOperation(ctx, op.publicPath(), started, hasIdentity, identity, record, completed)
	}()

	if err := p.handleOperation(ctx, w, r, op, p.reporter != nil && hasIdentity, &record); err != nil {
		writeHTTPError(w, &record, err)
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
		record.reason = interruptionReason(ctx)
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
				event.InputTokens = record.usage.inputTokens
				event.OutputTokens = record.usage.outputTokens
			}

			p.reporter.EnqueueModel(event)
		}
	}

	logModelRequest(ctx, p.logger, operationPath, started, record, !completed)
}

// handleOperation 执行单次模型推理主流程：
// 校验入口与正文 -> 查快照鉴权选路 -> 改写模型名并转发上游 -> 挂接用量提取并流式写回。
func (p *Proxy) handleOperation(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	op usageOperation,
	reportUsage bool,
	record *requestLog,
) error {
	// 1. 校验入口头、编码并按上限读取请求体。
	entry, ok := aidataplane.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	if !identityEncoding(r.Header) {
		return errUnsupportedEncoding
	}

	body, err := readRequestBody(ctx, w, r.Body, p.maxBodyBytes)
	if err != nil {
		return err
	}

	// 2. 捕获不可变快照，解析请求模型并完成 ConsumerKey 鉴权与路由匹配。
	snapshot, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable
	}

	var req *request
	if op == responsesUsageOp {
		req, err = parseResponses(body)
	} else {
		req, err = parseRequest(body)
	}

	if err != nil {
		return errInvalidArgument
	}

	backend, err := snapshot.ResolveModel(entry, req.model, r.Header.Values("Authorization"), time.Now().UTC())
	if err != nil {
		if errors.Is(err, xds.ErrModelBackendUnavailable) {
			record.routeName = backend.RouteName
			record.consumerName = backend.ConsumerName
			record.requestedModel = req.model
		}

		return resolveError(err)
	}

	record.routeName = backend.RouteName
	record.consumerName = backend.ConsumerName
	record.backendName = backend.Name
	record.requestedModel = req.model
	record.upstreamModel = cmp.Or(backend.ModelNameOverride, req.model)

	// 3. 按后端映射改写模型名，构造隔离的出站请求并发往 Envoy 出口。
	payload, err := rewriteModel(body, req, backend.ModelNameOverride)
	if err != nil {
		return errInternal
	}

	outbound, err := newOutboundRequest(ctx, backend, payload, r.Header.Values("Accept"), op.upstreamPath())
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

	// 4. 挂接响应流用量提取并按流式/非流式写回下游；已开始写回后出错交由 net/http 中止连接。
	record.statusCode = upstream.StatusCode
	if reportUsage || p.logger.Enabled(ctx, slog.LevelDebug) {
		if tracker := newUsageTracker(upstream, op); tracker != nil {
			upstream.Body = tracker
			defer func() { record.usage = tracker.result() }()
		}
	}

	if err := writeUpstreamResponse(ctx, w, upstream, p.logger); err != nil {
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
			record.reason = interruptionReason(ctx)
		}

		logModelRequest(ctx, p.logger, aidataplane.ModelListPath, started, record, !completed)
	}()

	if err := p.handleModels(w, r, &record); err != nil {
		writeHTTPError(w, &record, err)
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

	models, err := snapshot.ListModels(entry, r.Header.Values("Authorization"), time.Now().UTC())
	if err != nil {
		return resolveError(err)
	}

	result := modelList{Object: "list", Data: make([]modelItem, 0, len(models))}
	for _, m := range models {
		result.Data = append(result.Data, modelItem{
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

func (w streamWriter) Write(data []byte) (int, error) {
	n, err := w.response.Write(data)
	if err != nil {
		return n, err
	}

	return n, w.controller.Flush()
}

func writeMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	WriteError(w, http.StatusMethodNotAllowed, "MODEL_METHOD_NOT_ALLOWED", "HTTP method is not allowed for this model operation")
}

func readRequestBody(ctx context.Context, w http.ResponseWriter, body io.ReadCloser, limit int64) ([]byte, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, body, limit))
	if err == nil {
		return data, nil
	}

	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, errRequestTooLarge
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return nil, errDeadlineExceeded
		}

		return nil, errCanceled
	}

	return nil, errRequestReadFailed
}

func writeHTTPError(w http.ResponseWriter, record *requestLog, err error) {
	he, ok := errors.AsType[*httpError](err)
	if !ok {
		he = errInternal
	}

	record.statusCode = he.status
	record.reason = he.reason
	WriteError(w, he.status, he.reason, he.message)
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

func identityEncoding(headers http.Header) bool {
	for _, encoding := range headers.Values("Content-Encoding") {
		if value := strings.TrimSpace(encoding); value != "" && !strings.EqualFold(value, "identity") {
			return false
		}
	}

	return true
}

func newOutboundRequest(
	ctx context.Context,
	backend xds.ModelBackend,
	body []byte,
	accept []string,
	operationPath string,
) (*http.Request, error) {
	path, err := url.JoinPath("/", backend.Schema.Prefix, operationPath)
	if err != nil {
		return nil, fmt.Errorf("build model operation path: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-egress"+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build model request: %w", err)
	}

	// 从零构造出站请求，不继承客户端 URL、认证、分帧、Trailer 或 Envoy 控制 Header。
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(aidataplane.TargetHeader, backend.TargetName)
	req.Header["Accept"] = slices.Clone(accept)
	req.Header["User-Agent"] = []string{""}
	backend.ApplyAuthentication(req.Header)

	return req, nil
}

func writeUpstreamResponse(
	ctx context.Context,
	response http.ResponseWriter,
	upstream *http.Response,
	logger *slog.Logger,
) error {
	defer func() {
		if err := upstream.Body.Close(); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "Failed to close upstream response body", "err", err)
		}
	}()

	for name, values := range endToEndHeaders(upstream.Header) {
		for _, value := range values {
			response.Header().Add(name, value)
		}
	}

	trailers := endToEndHeaders(upstream.Trailer)
	for name := range trailers {
		response.Header().Add("Trailer", name)
	}

	response.WriteHeader(upstream.StatusCode)

	controller := http.NewResponseController(response)
	var destination io.Writer = response
	mediaType, _, mediaErr := mime.ParseMediaType(upstream.Header.Get("Content-Type"))
	if (mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")) || upstream.ContentLength < 0 {
		// 先交付响应头，即使上游尚未发送第一个事件也不会等待整条流结束。
		if err := controller.Flush(); err != nil {
			return err
		}

		destination = streamWriter{response: response, controller: controller}
	}

	if _, err := io.Copy(destination, upstream.Body); err != nil {
		return err
	}

	// Trailer 在读取到 EOF 后才完整；未提前声明的字段使用原生 TrailerPrefix。
	for name, values := range endToEndHeaders(upstream.Trailer) {
		key := name
		if _, announced := trailers[name]; !announced {
			key = http.TrailerPrefix + name
		}

		response.Header()[key] = values
	}

	return nil
}

func endToEndHeaders(source http.Header) http.Header {
	headers := source.Clone()
	for _, connection := range source.Values("Connection") {
		for name := range strings.SplitSeq(connection, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range [...]string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		headers.Del(name)
	}

	return headers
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
		if record.usage.inputTokens != nil {
			inputTokens = slog.Uint64Value(*record.usage.inputTokens)
		}

		if record.usage.outputTokens != nil {
			outputTokens = slog.Uint64Value(*record.usage.outputTokens)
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

func interruptionReason(ctx context.Context) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "DEADLINE_EXCEEDED"
	case errors.Is(ctx.Err(), context.Canceled):
		return "REQUEST_CANCELED"
	default:
		return "RESPONSE_INTERRUPTED"
	}
}
