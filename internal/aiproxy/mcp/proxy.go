package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/httpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
	"github.com/lgc202/ingate/internal/pkg/version"
)

var (
	errInvalidEntry         = &httpError{status: http.StatusBadRequest, reason: "INVALID_MCP_ENTRY", message: "invalid MCP entry"}
	errOriginForbidden      = &httpError{status: http.StatusForbidden, reason: "MCP_ORIGIN_FORBIDDEN", message: "MCP origin is not allowed"}
	errMethodNotAllowed     = &httpError{status: http.StatusMethodNotAllowed, reason: "MCP_METHOD_NOT_ALLOWED", message: "MCP entry only accepts POST", allow: http.MethodPost}
	errUnsupportedEncoding  = &httpError{status: http.StatusBadRequest, reason: "MCP_ENCODING_UNSUPPORTED", message: "compressed MCP requests are not supported"}
	errRequestTooLarge      = &httpError{status: http.StatusRequestEntityTooLarge, reason: "MCP_REQUEST_TOO_LARGE", message: "MCP request body is too large"}
	errRequestReadFailed    = &httpError{status: http.StatusBadRequest, reason: "MCP_REQUEST_READ_FAILED", message: "cannot read MCP request body"}
	errUnauthorized         = &httpError{status: http.StatusUnauthorized, reason: "MCP_UNAUTHORIZED", message: "invalid or expired API key"}
	errForbidden            = &httpError{status: http.StatusForbidden, reason: "MCP_FORBIDDEN", message: "API key is not authorized for this MCP request"}
	errRouteNotFound        = &httpError{status: http.StatusNotFound, reason: "MCP_ROUTE_NOT_FOUND", message: "MCP route is not available at this entry"}
	errUnavailable          = &httpError{status: http.StatusServiceUnavailable, reason: "MCP_UNAVAILABLE", message: "MCP service is unavailable"}
	errRateLimitUnavailable = &httpError{status: http.StatusServiceUnavailable, reason: "RATE_LIMIT_UNAVAILABLE", message: "rate limit service is unavailable"}
	errForwardFailed        = &httpError{status: http.StatusBadGateway, reason: "MCP_FORWARD_FAILED", message: "MCP forwarding failed"}
	errCanceled             = &httpError{status: httpproxy.StatusClientClosedRequest, reason: "REQUEST_CANCELED", message: "request was canceled"}
	errDeadlineExceeded     = &httpError{status: http.StatusGatewayTimeout, reason: "DEADLINE_EXCEEDED", message: "request deadline exceeded"}
	errInternal             = &httpError{status: http.StatusInternalServerError, reason: "INTERNAL_SERVER_ERROR", message: "internal server error"}
)

// AccessLogReporter 接收 MCP 访问日志，并统计缺少公网请求标识而无法关联的记录。
type AccessLogReporter interface {
	EnqueueMCP(*alsv1.MCPLog)
	SkipMissingIdentity()
}

// Options 配置 MCP 代理的运行依赖与请求体上限。
type Options struct {
	XDS          *xds.Client
	Client       *http.Client
	MaxBodyBytes int64
	Logger       *slog.Logger
	Reporter     AccessLogReporter
	RateLimiter  *ratelimit.Client
}

// Proxy 处理受保护 Unix 入口上的 MCP Streamable HTTP 请求。
// 负责同源校验、协议信封验证、鉴权选路、限流判定、多后端工具聚合、工具调用转发与访问日志记录。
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
	message    string
	allow      string
	retryAfter string
	rpcCode    int
	id         json.RawMessage
}

type requestLog struct {
	entry        aidataplane.Entry
	namespace    string
	routeName    string
	consumerName string
	backendName  string
	mcpMethod    string
	mcpName      string
	statusCode   int
	reason       string
}

type jsonRPCResult struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type discoverResult struct {
	ResultType string `json:"resultType"`
	mcpsdk.Cacheable
	SupportedVersions []string                         `json:"supportedVersions"`
	Capabilities      mcpsdk.ServerCapabilities        `json:"capabilities"`
	Meta              map[string]mcpsdk.Implementation `json:"_meta"`
}

type toolsListResult struct {
	ResultType string `json:"resultType"`
	mcpsdk.Cacheable
	Tools []json.RawMessage `json:"tools"`
}

// New 构造 MCP 代理；xDS 客户端生命周期与出口连接池清理由组合根管理。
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

// ServeHTTP 负责单次 MCP 请求的观测与错误收口，确保即使流式中断也上报最终日志。
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	started := time.Now()
	identity, hasIdentity := accesslog.ParseRequestIdentity(r.Header)
	var record requestLog
	completed := false
	defer func() {
		p.finishRequest(ctx, r.URL.Path, started, hasIdentity, identity, record, completed)
	}()

	if err := p.handleRequest(ctx, w, r, &record); err != nil {
		writeHTTPError(w, &record, err)
	}

	completed = true
}

func (p *Proxy) finishRequest(
	ctx context.Context,
	path string,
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
			event := &alsv1.MCPLog{
				RequestId:    identity.ID,
				StartTime:    timestamppb.New(identity.StartTime),
				Namespace:    record.namespace,
				RouteName:    record.routeName,
				ConsumerName: record.consumerName,
				BackendName:  record.backendName,
				McpMethod:    accesslog.Truncate(record.mcpMethod, accesslog.MaxMCPMethodRunes),
				McpName:      accesslog.Truncate(record.mcpName, accesslog.MaxMCPNameRunes),
				Interrupted:  !completed,
				Reason:       record.reason,
			}
			if record.statusCode > 0 {
				event.StatusCode = uint32(record.statusCode)
			}

			p.reporter.EnqueueMCP(event)
		}
	}

	logMCPRequest(ctx, p.logger, path, started, record, !completed)
}

// handleRequest 执行单次 MCP 请求主流程：
// 校验入口/同源/HTTP方法与正文 -> 预解析 JSON-RPC ID -> 查快照鉴权选路由 -> 分派具体 MCP 方法。
func (p *Proxy) handleRequest(ctx context.Context, w http.ResponseWriter, r *http.Request, record *requestLog) error {
	// 1. 校验入口头、浏览器同源限制、POST 方法、编码并按上限读取正文。
	entry, ok := aidataplane.ParseEntry(r.Header)
	if !ok {
		return errInvalidEntry
	}

	record.entry = entry
	record.namespace = accesslog.HostNamespace(entry.HostName)
	if !sameOrigin(r) {
		return errOriginForbidden
	}

	if r.Method != http.MethodPost {
		return errMethodNotAllowed
	}

	if !httpproxy.IdentityEncoding(r.Header) {
		return errUnsupportedEncoding
	}

	body, err := readRequestBody(ctx, w, r.Body, p.maxBodyBytes)
	if err != nil {
		return err
	}

	// 2. 预先解析 JSON-RPC 以便在 401/403/404/503 错误中回显请求 ID，但路由与鉴权仍优先于协议错误。
	msg, messageErr := parseRequest(r.Header, body)
	var requestID json.RawMessage
	if messageErr == nil {
		requestID = msg.id
	}

	// 3. 捕获不可变快照并完成路径精确匹配与 ConsumerKey 鉴权。
	snapshot, loaded := p.xds.Snapshot()
	if !loaded {
		return errUnavailable.withID(requestID)
	}

	route, err := snapshot.ResolveMCP(entry, r.URL.EscapedPath(), r.Header.Values("Authorization"), time.Now().UTC())
	record.routeName = route.RouteName
	record.consumerName = route.ConsumerName
	if err != nil {
		switch {
		case errors.Is(err, xds.ErrConsumerUnauthorized):
			return errUnauthorized.withID(requestID)
		case errors.Is(err, xds.ErrConsumerForbidden):
			return errForbidden.withID(requestID)
		case errors.Is(err, xds.ErrMCPRouteNotFound):
			return errRouteNotFound.withID(requestID)
		default:
			return errInternal.withID(requestID)
		}
	}

	// 4. 鉴权通过后再返回协议错误，或分派具体 MCP 方法。
	if messageErr != nil {
		return messageErr
	}

	record.mcpMethod = msg.method
	record.mcpName = msg.name

	return p.dispatch(ctx, w, r, route, msg, record)
}

// dispatch 按 MCP 方法分派：通知返回 202；discover/ping/tools/list 本地应答；tools/call 流式转发上游。
func (p *Proxy) dispatch(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	route xds.MCPRoute,
	msg message,
	record *requestLog,
) error {
	if len(msg.id) == 0 {
		record.statusCode = http.StatusAccepted
		w.WriteHeader(http.StatusAccepted)

		return nil
	}

	var result any
	switch msg.method {
	case methodDiscover:
		result = discoverResult{
			ResultType:        "complete",
			Cacheable:         mcpsdk.Cacheable{CacheScope: "private"},
			SupportedVersions: []string{Version},
			Capabilities:      mcpsdk.ServerCapabilities{Tools: &mcpsdk.ToolCapabilities{}},
			Meta: map[string]mcpsdk.Implementation{
				mcpsdk.MetaKeyServerInfo: {Name: route.RouteName, Version: version.Get().String()},
			},
		}
	case "ping":
		result = struct{}{}
	case methodListTools:
		if msg.hasCursor {
			return &protocolError{code: codeInvalidParams, message: "cursor is not supported on MCP route", id: msg.id}
		}

		if err := p.checkRateLimit(ctx, route); err != nil {
			return withErrorID(err, msg.id)
		}

		tools, err := p.aggregateTools(ctx, route)
		if err != nil {
			return withErrorID(err, msg.id)
		}

		result = toolsListResult{
			ResultType: "complete",
			Cacheable:  mcpsdk.Cacheable{CacheScope: "private"},
			Tools:      tools,
		}
	case methodCallTool:
		upstream, err := p.callTool(ctx, r, route, msg, record)
		if err != nil {
			return withErrorID(err, msg.id)
		}

		record.statusCode = upstream.StatusCode
		if err := httpproxy.WriteUpstreamResponse(ctx, w, upstream, p.logger); err != nil {
			// defer 记录中断结果；net/http 负责终止已经开始的响应。
			panic(http.ErrAbortHandler)
		}

		return nil
	default:
		return &protocolError{code: codeMethodNotFound, message: "method not supported on MCP route", id: msg.id}
	}

	body, err := json.Marshal(jsonRPCResult{Version: "2.0", ID: msg.id, Result: result})
	if err != nil {
		return errForwardFailed.withID(msg.id)
	}

	record.statusCode = http.StatusOK
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		panic(http.ErrAbortHandler)
	}

	return nil
}

func (p *Proxy) checkRateLimit(ctx context.Context, route xds.MCPRoute) error {
	if !route.RateLimit.HasRules(false) {
		return nil
	}

	if p.rateLimiter == nil {
		failClosed := route.RateLimit.FailClosed(false)
		p.logger.WarnContext(ctx, "rate limit policy client is not configured",
			"namespace", route.RateLimit.Namespace, "route", route.RateLimit.RouteName, "fail_closed", failClosed)
		if failClosed {
			return errRateLimitUnavailable
		}

		return nil
	}

	decision := p.rateLimiter.Check(ctx, ratelimit.ScopeMCPRoute, route.RateLimit)
	if decision.Err != nil {
		return decision.Err
	}

	if decision.Unavailable {
		return errRateLimitUnavailable
	}

	if decision.Allowed {
		return nil
	}

	return &httpError{
		status:     http.StatusTooManyRequests,
		reason:     "RATE_LIMIT_EXCEEDED",
		message:    "rate limit exceeded",
		retryAfter: ratelimit.RetryAfterHeader(decision.RetryAfter),
		rpcCode:    codeRateLimitExceeded,
	}
}

func (e *httpError) Error() string {
	return e.reason + ": " + e.message
}

func (e *httpError) withID(id json.RawMessage) *httpError {
	copied := *e
	copied.id = id

	return &copied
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

func writeHTTPError(w http.ResponseWriter, record *requestLog, err error) {
	if pe, ok := errors.AsType[*protocolError](err); ok {
		status := http.StatusBadRequest
		if pe.code == codeMethodNotFound || pe.code == codeInvalidParams {
			status = http.StatusOK
		}

		record.statusCode = status
		record.reason = protocolErrorReason(pe.code)
		writeJSONRPCError(w, status, pe.code, pe.message, pe.id, pe.data)

		return
	}

	he, ok := errors.AsType[*httpError](err)
	if !ok {
		he = errInternal
	}

	if he.allow != "" {
		w.Header().Set("Allow", he.allow)
	}

	if he.status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	if he.retryAfter != "" {
		w.Header().Set("Retry-After", he.retryAfter)
	}

	record.statusCode = he.status
	record.reason = he.reason
	code := he.rpcCode
	if code == 0 {
		code = codeInvalidRequest
		if he.status >= http.StatusInternalServerError {
			code = codeInternalError
		}
	}

	writeJSONRPCError(w, he.status, code, he.message, he.id, nil)
}

func withErrorID(err error, id json.RawMessage) error {
	if _, ok := errors.AsType[*protocolError](err); ok {
		return err
	}

	if errors.Is(err, context.Canceled) {
		return errCanceled.withID(id)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return errDeadlineExceeded.withID(id)
	}

	if he, ok := errors.AsType[*httpError](err); ok {
		return he.withID(id)
	}

	return errInternal.withID(id)
}

func protocolErrorReason(code int) string {
	switch code {
	case codeParseError:
		return "MCP_PARSE_ERROR"
	case codeHeaderMismatch:
		return "MCP_HEADER_MISMATCH"
	case codeUnsupportedProtocolVersion:
		return "MCP_UNSUPPORTED_PROTOCOL_VERSION"
	case codeMethodNotFound:
		return "MCP_METHOD_NOT_FOUND"
	case codeInvalidParams:
		return "MCP_INVALID_PARAMS"
	case codeInternalError:
		return "MCP_INTERNAL_ERROR"
	default:
		return "MCP_INVALID_REQUEST"
	}
}

// sameOrigin 校验 Origin 与可信外部入口同源。可信 authority 只有 Envoy 已匹配的请求 Host；
// scheme 由 Envoy 写入受保护的 Unix 入口，不采信客户端 Forwarded/X-Forwarded-*。
func sameOrigin(request *http.Request) bool {
	origins := request.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}

	if len(origins) != 1 {
		return false
	}

	parsed, err := url.Parse(origins[0])
	if err != nil {
		return false
	}

	scheme := "http"
	if request.Header.Get(aidataplane.EntrySchemeHeader) == "https" {
		scheme = "https"
	}

	if parsed.Scheme != scheme || parsed.Host == "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(origins[0], "#") {
		return false
	}

	originHost, originPort, originOK := httpAuthority(scheme, parsed.Host)
	entryHost, entryPort, entryOK := httpAuthority(scheme, request.Host)

	return originOK && entryOK && originHost == entryHost && originPort == entryPort
}

// httpAuthority 只接受合法 HTTP authority，补齐默认端口并规范化 IP 字面量。
func httpAuthority(scheme, authority string) (string, uint64, bool) {
	parsed, err := url.Parse(scheme + "://" + authority)
	if err != nil || parsed.Host != authority || parsed.User != nil || parsed.Hostname() == "" {
		return "", 0, false
	}

	host := strings.ToLower(parsed.Hostname())
	if strings.HasPrefix(authority, "[") || strings.ContainsAny(host, " :/\\?#@%") {
		if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" && strings.HasPrefix(authority, "[") {
			host = ip.String()
		} else {
			return "", 0, false
		}
	}

	port := uint64(80)
	if scheme == "https" {
		port = 443
	}

	if parsed.Port() != "" {
		port, err = strconv.ParseUint(parsed.Port(), 10, 16)
		if err != nil || port == 0 {
			return "", 0, false
		}
	} else if strings.HasSuffix(authority, ":") {
		return "", 0, false
	}

	return host, port, true
}

func logMCPRequest(
	ctx context.Context,
	logger *slog.Logger,
	path string,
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

	logger.LogAttrs(ctx, level, "mcp request",
		slog.String("path", path),
		slog.Int("listener_port", int(record.entry.Port)),
		slog.String("entry", record.entry.HostName),
		slog.String("route", record.routeName),
		slog.String("consumer", record.consumerName),
		slog.String("mcp_method", record.mcpMethod),
		slog.String("mcp_name", record.mcpName),
		slog.Int("code", record.statusCode),
		slog.String("reason", record.reason),
		slog.Bool("interrupted", interrupted),
		slog.Float64("latency", time.Since(start).Seconds()),
	)
}
