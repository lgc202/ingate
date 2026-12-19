// Package extproc 实现 Envoy 单跳合流 ext_proc 服务，统一执行防伪头剥离、Consumer 鉴权、
// 业务账号识别、登录路由定向采样绑定与官方内置安全插件链。
package extproc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocfv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lgc202/ingate/internal/dataplane/edge/policy"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/session"
)

const (
	defaultMaxSamplingInflight = 16
	maxSamplingBodyBytes       = 64 * 1024
	sessionOpTimeout           = 15 * time.Millisecond
)

// SnapshotReader 提供无锁只读 EdgeSnapshot 访问。
type SnapshotReader interface {
	Snapshot() (*snapshot.Snapshot, bool)
}

// Option 配置 ext_proc 服务端的可选依赖（会话存储、内置插件链、采样并发上限与日志）。
type Option func(*Server)

// WithSessionStore 注入不透明登录态会话映射存储（单机内存或集群 Redis+热缓存）。
func WithSessionStore(store session.Store) Option {
	return func(s *Server) {
		s.sessions = store
	}
}

// WithPluginRegistry 注入官方内置签名 ext_proc 插件注册表。
func WithPluginRegistry(reg *Registry) Option {
	return func(s *Server) {
		s.plugins = reg
	}
}

// WithMaxSamplingInflight 设置登录路由定向采样的最大并发流数，超限时平滑跳过采样。
func WithMaxSamplingInflight(limit int) Option {
	return func(s *Server) {
		if limit > 0 {
			s.samplingSem = make(chan struct{}, limit)
		}
	}
}

// WithLogger 注入结构化日志记录器。
func WithLogger(logger *slog.Logger) Option {
	return func(s *Server) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// Server 实现 Envoy ext_proc/v3 ExternalProcessorServer。
type Server struct {
	extprocsvcv3.UnimplementedExternalProcessorServer

	snapshots   SnapshotReader
	policy      *policy.Service
	sessions    session.Store
	plugins     *Registry
	samplingSem chan struct{}
	logger      *slog.Logger
	now         func() time.Time
}

type streamState struct {
	samplingRule    *snapshot.AccountRule
	samplingAccount string
	samplingToken   string
	responseGzip    bool
	responseStatus  int
	semHeld         bool
}

var _ extprocsvcv3.ExternalProcessorServer = (*Server)(nil)

// NewServer 构造单跳合流 ext_proc 服务端。
func NewServer(snapshots SnapshotReader, policySvc *policy.Service, opts ...Option) *Server {
	s := &Server{
		snapshots:   snapshots,
		policy:      policySvc,
		samplingSem: make(chan struct{}, defaultMaxSamplingInflight),
		logger:      slog.New(slog.DiscardHandler),
		now:         time.Now,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	return s
}

// Process 处理 Envoy 双向 ext_proc 流；普通路由单跳 REQUEST_HEADERS=SEND，
// 仅命中配置的登录路由时动态下发 ModeOverride 开启有界请求/响应采样。
func (s *Server) Process(stream extprocsvcv3.ExternalProcessor_ProcessServer) error {
	state := &streamState{}
	defer s.releaseSamplingSem(state)

	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		resp := s.handleMessage(stream.Context(), state, req)
		if err := stream.Send(resp); err != nil {
			return err
		}
	}
}

func (s *Server) handleMessage(ctx context.Context, state *streamState, req *extprocsvcv3.ProcessingRequest) *extprocsvcv3.ProcessingResponse {
	switch payload := req.GetRequest().(type) {
	case *extprocsvcv3.ProcessingRequest_RequestHeaders:
		return s.handleRequestHeaders(ctx, state, payload.RequestHeaders)
	case *extprocsvcv3.ProcessingRequest_RequestBody:
		return s.handleRequestBody(state, payload.RequestBody)
	case *extprocsvcv3.ProcessingRequest_ResponseHeaders:
		return s.handleResponseHeaders(state, payload.ResponseHeaders)
	case *extprocsvcv3.ProcessingRequest_ResponseBody:
		return s.handleResponseBody(ctx, state, payload.ResponseBody)
	default:
		return &extprocsvcv3.ProcessingResponse{
			Response: &extprocsvcv3.ProcessingResponse_RequestHeaders{
				RequestHeaders: &extprocsvcv3.HeadersResponse{},
			},
		}
	}
}

func (s *Server) handleRequestHeaders(ctx context.Context, state *streamState, headersReq *extprocsvcv3.HttpHeaders) *extprocsvcv3.ProcessingResponse {
	// 入口始终剥离客户端可能伪造的内部身份与降级标记头。
	mutation := &extprocsvcv3.HeaderMutation{
		RemoveHeaders: []string{
			gateway.ConsumerHeader,
			gateway.ConsumerUIDHeader,
			gateway.PrincipalHeader,
			gateway.SessionDegradedHeader,
		},
	}

	headerMap := headersReq.GetHeaders()
	namespace, routeName := extractTrustedRouteContext(ctx)
	host := extractHeader(headerMap, ":authority")
	if host == "" {
		host = extractHeader(headerMap, "host")
	}

	reqPath := stripQuery(extractHeader(headerMap, ":path"))
	method := extractHeader(headerMap, ":method")

	if s.plugins != nil {
		act := s.plugins.RunRequestHeaders(ctx, RequestContext{
			Namespace: namespace,
			Host:      host,
			Method:    method,
			Path:      reqPath,
			ClientIP:  extractClientIP(headerMap),
			Headers:   headersToMap(headerMap),
		})
		if act.RejectStatus != 0 {
			return immediateErrorResponse(act.RejectStatus, act.RejectBody, 0)
		}

		for k, v := range act.SetHeaders {
			appendOverwriteHeader(mutation, k, v)
		}

		mutation.RemoveHeaders = append(mutation.RemoveHeaders, act.RemoveHeader...)
	}

	metaFields := make(map[string]any)
	var snap *snapshot.Snapshot
	if s.snapshots != nil {
		if loaded, ok := s.snapshots.Snapshot(); ok {
			snap = loaded
		}
	}

	if snap != nil && routeName != "" {
		if routePol, found := snap.LookupHTTPRoutePolicy(namespace, routeName); found {
			if blocked := s.checkHTTPRouteRateLimit(ctx, routePol); blocked != nil {
				return blocked
			}
		}
	}

	authHeader := extractHeader(headerMap, "authorization")
	if authHeader != "" && snap != nil {
		if id, authed := snap.AuthenticateConsumer(namespace, []string{authHeader}, s.now().UTC()); authed {
			if blocked := s.checkConsumerRateLimit(ctx, id); blocked != nil {
				return blocked
			}

			appendOverwriteHeader(mutation, gateway.ConsumerHeader, id.ConsumerName)
			appendOverwriteHeader(mutation, gateway.ConsumerUIDHeader, id.ConsumerUID)
			metaFields["consumer_name"] = id.ConsumerName
			metaFields["consumer_uid"] = id.ConsumerUID
			metaFields["namespace"] = id.Namespace
		}
	}

	var modeOverride *extprocfv3.ProcessingMode
	if snap != nil {
		if rule, matched := snap.MatchAccountRule(namespace, host); matched {
			if rule.LoginPath != "" && reqPath == rule.LoginPath {
				modeOverride = s.tryEnableLoginSampling(state, rule, mutation)
			} else {
				blockedResp := s.applyAccountRecognition(ctx, snap, rule, headerMap, mutation, metaFields)
				if blockedResp != nil {
					return blockedResp
				}
			}
		}
	}

	var dynamicMeta *structpb.Struct
	if len(metaFields) > 0 {
		dynamicMeta, _ = structpb.NewStruct(map[string]any{
			gateway.IdentityMetadataNamespace: metaFields,
		})
	}

	return &extprocsvcv3.ProcessingResponse{
		Response: &extprocsvcv3.ProcessingResponse_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HeadersResponse{
				Response: &extprocsvcv3.CommonResponse{
					HeaderMutation: mutation,
				},
			},
		},
		DynamicMetadata: dynamicMeta,
		ModeOverride:    modeOverride,
	}
}

func (s *Server) tryEnableLoginSampling(state *streamState, rule snapshot.AccountRule, mutation *extprocsvcv3.HeaderMutation) *extprocfv3.ProcessingMode {
	if s.sessions == nil {
		return nil
	}

	select {
	case s.samplingSem <- struct{}{}:
		ruleCopy := rule
		state.samplingRule = &ruleCopy
		state.semHeld = true
		// 向登录上游声明 Accept-Encoding: identity，避免大体积压缩体解包开销。
		appendOverwriteHeader(mutation, "accept-encoding", "identity")

		return &extprocfv3.ProcessingMode{
			RequestBodyMode:    extprocfv3.ProcessingMode_BUFFERED,
			ResponseHeaderMode: extprocfv3.ProcessingMode_SEND,
			ResponseBodyMode:   extprocfv3.ProcessingMode_BUFFERED,
		}
	default:
		// 采样并发打满时平滑降级跳过采样，绝不阻塞登录流量。
		return nil
	}
}

func (s *Server) applyAccountRecognition(
	ctx context.Context,
	snap *snapshot.Snapshot,
	rule snapshot.AccountRule,
	headers *corev3.HeaderMap,
	mutation *extprocsvcv3.HeaderMutation,
	metaFields map[string]any,
) *extprocsvcv3.ProcessingResponse {
	principal, degraded, err := s.resolvePrincipal(ctx, rule, headers)
	if err != nil {
		s.logger.WarnContext(ctx, "account principal lookup failed", "rule", rule.Name, "error", err)
	}

	if degraded {
		if rule.FailClosed {
			return immediateErrorResponse(typev3.StatusCode_ServiceUnavailable, "session store degraded", 0)
		}

		appendOverwriteHeader(mutation, gateway.SessionDegradedHeader, "true")
		metaFields["session_degraded"] = true

		return nil
	}

	if principal == "" {
		return nil
	}

	if snap.IsAccountBlocked(rule.Namespace, principal, s.now().UTC()) {
		return immediateErrorResponse(typev3.StatusCode_Forbidden, "account blocked", 0)
	}

	if blocked := s.checkAccountRateLimit(ctx, rule, principal); blocked != nil {
		return blocked
	}

	appendOverwriteHeader(mutation, gateway.PrincipalHeader, principal)
	metaFields["principal"] = principal
	metaFields["namespace"] = rule.Namespace

	return nil
}

func (s *Server) resolvePrincipal(ctx context.Context, rule snapshot.AccountRule, headers *corev3.HeaderMap) (string, bool, error) {
	switch rule.PrincipalSource {
	case gateway.PrincipalSourceHeader:
		return strings.TrimSpace(extractHeader(headers, rule.ExtractorKey)), false, nil
	case gateway.PrincipalSourceJWTClaim:
		return extractJWTClaim(extractHeader(headers, "authorization"), rule.ExtractorKey), false, nil
	case gateway.PrincipalSourceSessionCookie:
		cookieName := rule.SessionCookieName
		if cookieName == "" {
			cookieName = rule.ExtractorKey
		}

		token := extractCookieValue(extractHeader(headers, "cookie"), cookieName)
		if token == "" || s.sessions == nil {
			return "", false, nil
		}

		return s.lookupSessionPrincipal(ctx, rule.Namespace, token)
	case gateway.PrincipalSourceSessionHeader:
		headerName := rule.SessionHeaderName
		if headerName == "" {
			headerName = rule.ExtractorKey
		}

		token := strings.TrimSpace(extractHeader(headers, headerName))
		if token == "" || s.sessions == nil {
			return "", false, nil
		}

		return s.lookupSessionPrincipal(ctx, rule.Namespace, token)
	default:
		return "", false, nil
	}
}

func (s *Server) lookupSessionPrincipal(ctx context.Context, namespace, token string) (string, bool, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, sessionOpTimeout)
	defer cancel()

	principal, err := s.sessions.Get(lookupCtx, namespace, session.HashToken(token))
	if errors.Is(err, session.ErrDegraded) {
		return "", true, err
	}

	if errors.Is(err, session.ErrNotFound) {
		return "", false, nil
	}

	if err != nil {
		return "", false, err
	}

	return principal.AccountID, false, nil
}

func (s *Server) handleRequestBody(state *streamState, bodyReq *extprocsvcv3.HttpBody) *extprocsvcv3.ProcessingResponse {
	if state.samplingRule != nil && bodyReq != nil && len(bodyReq.GetBody()) <= maxSamplingBodyBytes {
		field := state.samplingRule.LoginAccountField
		if field == "" {
			field = "username"
		}

		if acct := extractBodyField(bodyReq.GetBody(), field); acct != "" {
			state.samplingAccount = acct
		}
	}

	return &extprocsvcv3.ProcessingResponse{
		Response: &extprocsvcv3.ProcessingResponse_RequestBody{
			RequestBody: &extprocsvcv3.BodyResponse{},
		},
	}
}

func (s *Server) handleResponseHeaders(state *streamState, headersReq *extprocsvcv3.HttpHeaders) *extprocsvcv3.ProcessingResponse {
	if state.samplingRule != nil && headersReq != nil {
		hdrs := headersReq.GetHeaders()
		if statusStr := extractHeader(hdrs, ":status"); statusStr != "" {
			if code, err := strconv.Atoi(statusStr); err == nil {
				state.responseStatus = code
			}
		}

		if strings.Contains(strings.ToLower(extractHeader(hdrs, "content-encoding")), "gzip") {
			state.responseGzip = true
		}

		rule := state.samplingRule
		if rule.SessionCookieName != "" || rule.PrincipalSource == gateway.PrincipalSourceSessionCookie {
			cookieName := rule.SessionCookieName
			if cookieName == "" {
				cookieName = rule.ExtractorKey
			}

			if tok := extractSetCookieToken(hdrs, cookieName); tok != "" {
				state.samplingToken = tok
			}
		}

		if state.samplingToken == "" && (rule.SessionHeaderName != "" || rule.PrincipalSource == gateway.PrincipalSourceSessionHeader) {
			hdrName := rule.SessionHeaderName
			if hdrName == "" {
				hdrName = rule.ExtractorKey
			}

			if tok := strings.TrimSpace(extractHeader(hdrs, hdrName)); tok != "" {
				state.samplingToken = tok
			}
		}
	}

	return &extprocsvcv3.ProcessingResponse{
		Response: &extprocsvcv3.ProcessingResponse_ResponseHeaders{
			ResponseHeaders: &extprocsvcv3.HeadersResponse{},
		},
	}
}

func (s *Server) handleResponseBody(ctx context.Context, state *streamState, bodyReq *extprocsvcv3.HttpBody) *extprocsvcv3.ProcessingResponse {
	defer s.releaseSamplingSem(state)

	if state.samplingRule == nil || s.sessions == nil || bodyReq == nil {
		return continueResponseBody()
	}

	// 非 2xx 登录失败响应直接跳过，不绑定无效会话。
	if state.responseStatus != 0 && (state.responseStatus < 200 || state.responseStatus >= 300) {
		return continueResponseBody()
	}

	raw := bodyReq.GetBody()
	if len(raw) > maxSamplingBodyBytes {
		return continueResponseBody()
	}

	payload := raw
	if state.responseGzip && len(raw) > 0 {
		decoded, ok := boundedGunzip(raw, maxSamplingBodyBytes)
		if !ok {
			s.logger.WarnContext(ctx, "login sampling skipped oversized or invalid gzip body", "rule", state.samplingRule.Name)

			return continueResponseBody()
		}

		payload = decoded
	}

	rule := state.samplingRule
	if state.samplingAccount == "" {
		field := rule.LoginAccountField
		if field == "" {
			field = "username"
		}

		state.samplingAccount = extractBodyField(payload, field)
	}

	if state.samplingToken == "" && rule.SessionJSONField != "" {
		state.samplingToken = extractBodyField(payload, rule.SessionJSONField)
	}

	if state.samplingToken != "" && state.samplingAccount != "" {
		// 放行登录响应前同步落盘 session.Store（严格 15ms 硬超时），消除登录后紧随首包竞态。
		putCtx, cancel := context.WithTimeout(ctx, sessionOpTimeout)
		principal := session.Principal{
			Namespace: rule.Namespace,
			AccountID: state.samplingAccount,
			Username:  state.samplingAccount,
			Source:    string(rule.PrincipalSource),
		}
		if err := s.sessions.Put(putCtx, rule.Namespace, session.HashToken(state.samplingToken), principal, rule.SessionTTL); err != nil {
			s.logger.WarnContext(ctx, "login session store put failed", "rule", rule.Name, "error", err)
		}

		cancel()
	}

	return continueResponseBody()
}

func (s *Server) releaseSamplingSem(state *streamState) {
	if state.semHeld {
		<-s.samplingSem
		state.semHeld = false
	}
}
