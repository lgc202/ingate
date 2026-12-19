package extproc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	extprocfv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/dataplane/edge/policy"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	rlmem "github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/session"
	sessionmem "github.com/lgc202/ingate/internal/pkg/session/memory"
)

type staticSnapshotReader struct {
	snap *snapshot.Snapshot
}

func (r staticSnapshotReader) Snapshot() (*snapshot.Snapshot, bool) {
	return r.snap, r.snap != nil
}

type degradedSessionStore struct{}

func (degradedSessionStore) Put(_ context.Context, _, _ string, _ session.Principal, _ time.Duration) error {
	return session.ErrDegraded
}

func (degradedSessionStore) Get(_ context.Context, _, _ string) (session.Principal, error) {
	return session.Principal{}, session.ErrDegraded
}

func (degradedSessionStore) Delete(_ context.Context, _, _ string) error {
	return session.ErrDegraded
}

func TestLoginSamplingAndOpaqueSessionRecognition(t *testing.T) {
	now := time.Now().UTC()
	snap, err := snapshot.CompileResources(map[string]*aidataplanev1.Resource{
		"account-rule/default/portal": {
			Name: "account-rule/default/portal",
			Payload: &aidataplanev1.Resource_AccountRule{
				AccountRule: &aidataplanev1.AccountRule{
					Namespace:         "default",
					Name:              "portal",
					Host:              "portal.example.com",
					LoginPath:         "/api/login",
					PrincipalSource:   string(gateway.PrincipalSourceSessionCookie),
					ExtractorKey:      "SID",
					LoginAccountField: "username",
					SessionCookieName: "SID",
					SessionTtlSeconds: 600,
					Enabled:           true,
				},
			},
		},
		"blocked-account/default/mallory": {
			Name: "blocked-account/default/mallory",
			Payload: &aidataplanev1.Resource_BlockedAccount{
				BlockedAccount: &aidataplanev1.BlockedAccount{
					Namespace: "default",
					Principal: "mallory",
					Reason:    "credential stuffing",
				},
			},
		},
		"blocked-account/default/expired-bob": {
			Name: "blocked-account/default/expired-bob",
			Payload: &aidataplanev1.Resource_BlockedAccount{
				BlockedAccount: &aidataplanev1.BlockedAccount{
					Namespace: "default",
					Principal: "expired-bob",
					Reason:    "temp block",
					ExpiresAt: timestamppb.New(now.Add(-time.Minute)),
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileResources() error = %v", err)
	}

	sessions := sessionmem.New(1024)
	srv := NewServer(staticSnapshotReader{snap: snap}, nil, WithSessionStore(sessions))

	// 1. 模拟登录请求：应改写 Accept-Encoding: identity 并开启响应体定向采样。
	loginState := &streamState{}
	resp1 := srv.handleMessage(context.Background(), loginState, reqHeadersMsg(map[string]string{
		":authority": "portal.example.com:443",
		":path":      "/api/login",
		":method":    "POST",
	}))
	if resp1.GetModeOverride() == nil || resp1.GetModeOverride().GetResponseBodyMode() != extprocfv3.ProcessingMode_BUFFERED {
		t.Fatalf("login ModeOverride = %+v, want BUFFERED response body", resp1.GetModeOverride())
	}

	if got := findSetHeader(resp1.GetRequestHeaders().GetResponse().GetHeaderMutation(), "accept-encoding"); got != "identity" {
		t.Errorf("Accept-Encoding rewrite = %q, want identity", got)
	}

	// 2. 模拟请求体与 gzip 压缩登录响应：同步写入 session.Store。
	srv.handleMessage(context.Background(), loginState, &extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestBody{
			RequestBody: &extprocsvcv3.HttpBody{Body: []byte(`{"username":"alice","password":"secret"}`)},
		},
	})
	srv.handleMessage(context.Background(), loginState, &extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_ResponseHeaders{
			ResponseHeaders: &extprocsvcv3.HttpHeaders{
				Headers: makeHeaderMap(map[string]string{
					":status":          "200",
					"content-encoding": "gzip",
					"set-cookie":       "SID=opaque-tok-1; Path=/; HttpOnly",
				}),
			},
		},
	})
	srv.handleMessage(context.Background(), loginState, &extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_ResponseBody{
			ResponseBody: &extprocsvcv3.HttpBody{Body: mustGzip(t, []byte(`{"ok":true}`))},
		},
	})

	// 3. 紧随其后的业务请求携带不透明 Cookie，必须立即命中 principal=alice（零竞态）。
	bizState := &streamState{}
	bizResp := srv.handleMessage(context.Background(), bizState, reqHeadersMsg(map[string]string{
		":authority":            "portal.example.com",
		":path":                 "/api/orders",
		":method":               "GET",
		"cookie":                "SID=opaque-tok-1",
		gateway.PrincipalHeader: "spoofed-admin",
	}))
	if got := findSetHeader(bizResp.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.PrincipalHeader); got != "alice" {
		t.Errorf("principal header = %q, want alice", got)
	}

	if bizResp.GetDynamicMetadata().AsMap()[gateway.IdentityMetadataNamespace].(map[string]any)["principal"] != "alice" {
		t.Errorf("dynamic metadata missing principal=alice: %+v", bizResp.GetDynamicMetadata().AsMap())
	}

	// 4. 被封禁账号必须返回 403，而已过期封禁条目必须放行。
	_ = sessions.Put(context.Background(), "default", session.HashToken("bad-tok"), session.Principal{Namespace: "default", AccountID: "mallory"}, time.Minute)
	blockedResp := srv.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "portal.example.com",
		":path":      "/api/orders",
		"cookie":     "SID=bad-tok",
	}))
	if blockedResp.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_Forbidden {
		t.Errorf("blocked account status = %v, want 403", blockedResp.GetImmediateResponse().GetStatus().GetCode())
	}

	_ = sessions.Put(context.Background(), "default", session.HashToken("exp-tok"), session.Principal{Namespace: "default", AccountID: "expired-bob"}, time.Minute)
	expiredResp := srv.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "portal.example.com",
		":path":      "/api/orders",
		"cookie":     "SID=exp-tok",
	}))
	if got := findSetHeader(expiredResp.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.PrincipalHeader); got != "expired-bob" {
		t.Errorf("expired blocked account principal = %q, want expired-bob", got)
	}
}

func TestTrustedRouteMetadataAndHTTPRouteRateLimit(t *testing.T) {
	snap, err := snapshot.CompileResources(map[string]*aidataplanev1.Resource{
		"http-route-policy/team-a/orders": {
			Name: "http-route-policy/team-a/orders",
			Payload: &aidataplanev1.Resource_HttpRoutePolicy{
				HttpRoutePolicy: &aidataplanev1.HTTPRoutePolicy{
					Namespace: "team-a",
					RouteName: "orders",
					RateLimit: &aidataplanev1.RateLimitConfig{
						FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN,
						Rules: []*aidataplanev1.RateLimitRule{{
							Name:   "rpm",
							Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
							Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
							Limit:  1,
						}},
					},
				},
			},
		},
		"account-rule/team-a/orders-auth": {
			Name: "account-rule/team-a/orders-auth",
			Payload: &aidataplanev1.Resource_AccountRule{
				AccountRule: &aidataplanev1.AccountRule{
					Namespace:       "team-a",
					Name:            "orders-auth",
					Host:            "orders.example.com",
					PrincipalSource: string(gateway.PrincipalSourceHeader),
					ExtractorKey:    "x-user-id",
					Enabled:         true,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileResources() error = %v", err)
	}

	policySvc, err := policy.NewService(rlmem.New())
	if err != nil {
		t.Fatalf("policy.NewService() error = %v", err)
	}

	srv := NewServer(staticSnapshotReader{snap: snap}, policySvc)

	// 伪造客户端 x-ingate-namespace 请求头不得越权命中 team-a 规则。
	spoofResp := srv.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority":         "orders.example.com",
		":path":              "/v1/orders",
		"x-ingate-namespace": "team-a",
		"x-user-id":          "attacker",
	}))
	if got := findSetHeader(spoofResp.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.PrincipalHeader); got != "" {
		t.Fatalf("spoofed x-ingate-namespace matched team-a rule: principal=%q, want empty", got)
	}

	// 携带 Envoy 注入的可信 gRPC metadata：首次放行并识别账号，第二次触发 HTTPRoute 429 限流。
	trustedCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(
		gateway.ExtProcMetaNamespace, "team-a",
		gateway.ExtProcMetaRouteName, "orders",
	))
	first := srv.handleMessage(trustedCtx, &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "orders.example.com",
		":path":      "/v1/orders",
		"x-user-id":  "alice",
	}))
	if got := findSetHeader(first.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.PrincipalHeader); got != "alice" {
		t.Fatalf("first trusted request principal = %q, want alice", got)
	}

	second := srv.handleMessage(trustedCtx, &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "orders.example.com",
		":path":      "/v1/orders",
		"x-user-id":  "alice",
	}))
	if second.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_TooManyRequests {
		t.Fatalf("second trusted request status = %v, want 429 TooManyRequests", second.GetImmediateResponse().GetStatus().GetCode())
	}
}

func TestSessionDegradedModesAndZipBombDefense(t *testing.T) {
	makeSnap := func(failClosed bool) *snapshot.Snapshot {
		s, err := snapshot.CompileResources(map[string]*aidataplanev1.Resource{
			"account-rule/default/app": {
				Name: "account-rule/default/app",
				Payload: &aidataplanev1.Resource_AccountRule{
					AccountRule: &aidataplanev1.AccountRule{
						Namespace:         "default",
						Name:              "app",
						Host:              "app.example.com",
						LoginPath:         "/login",
						PrincipalSource:   string(gateway.PrincipalSourceSessionCookie),
						ExtractorKey:      "SID",
						SessionCookieName: "SID",
						FailClosed:        failClosed,
						Enabled:           true,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("CompileResources() error = %v", err)
		}

		return s
	}

	// FailOpen：写入 session_degraded=true 放行。
	srvOpen := NewServer(staticSnapshotReader{snap: makeSnap(false)}, nil, WithSessionStore(degradedSessionStore{}))
	respOpen := srvOpen.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "app.example.com",
		":path":      "/orders",
		"cookie":     "SID=miss",
	}))
	if got := findSetHeader(respOpen.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.SessionDegradedHeader); got != "true" {
		t.Errorf("FailOpen degraded header = %q, want true", got)
	}

	// FailClosed：返回 503。
	srvClosed := NewServer(staticSnapshotReader{snap: makeSnap(true)}, nil, WithSessionStore(degradedSessionStore{}))
	respClosed := srvClosed.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority": "app.example.com",
		":path":      "/orders",
		"cookie":     "SID=miss",
	}))
	if respClosed.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_ServiceUnavailable {
		t.Errorf("FailClosed status = %v, want 503", respClosed.GetImmediateResponse().GetStatus().GetCode())
	}

	// Zip Bomb：解压超过 64KB 必须丢弃并安全 Continue，不得返回 500。
	bomb := mustGzip(t, bytes.Repeat([]byte("A"), maxSamplingBodyBytes+2048))
	if _, ok := boundedGunzip(bomb, maxSamplingBodyBytes); ok {
		t.Error("boundedGunzip(oversized bomb) = ok, want false")
	}
}

func TestJWTClaimAndBuiltinIPBlocklistPlugin(t *testing.T) {
	snap, err := snapshot.CompileResources(map[string]*aidataplanev1.Resource{
		"account-rule/default/jwt": {
			Name: "account-rule/default/jwt",
			Payload: &aidataplanev1.Resource_AccountRule{
				AccountRule: &aidataplanev1.AccountRule{
					Namespace:       "default",
					Name:            "jwt",
					Host:            "jwt.example.com",
					PrincipalSource: string(gateway.PrincipalSourceJWTClaim),
					ExtractorKey:    "sub",
					Enabled:         true,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileResources() error = %v", err)
	}

	reg := NewRegistry(NewIPBlocklistPlugin([]string{"203.0.113.0/24"}))
	srv := NewServer(staticSnapshotReader{snap: snap}, nil, WithPluginRegistry(reg))

	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-99"}`))
	resp := srv.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority":      "jwt.example.com",
		":path":           "/v1/data",
		"authorization":   "Bearer hdr." + payload + ".sig",
		"x-forwarded-for": "198.51.100.5",
	}))
	if got := findSetHeader(resp.GetRequestHeaders().GetResponse().GetHeaderMutation(), gateway.PrincipalHeader); got != "user-99" {
		t.Errorf("JWT principal = %q, want user-99", got)
	}

	blocked := srv.handleMessage(context.Background(), &streamState{}, reqHeadersMsg(map[string]string{
		":authority":      "jwt.example.com",
		":path":           "/v1/data",
		"x-forwarded-for": "203.0.113.42, 10.0.0.1",
	}))
	if blocked.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_Forbidden {
		t.Errorf("IP blocklist status = %v, want 403", blocked.GetImmediateResponse().GetStatus().GetCode())
	}
}

func reqHeadersMsg(hdrs map[string]string) *extprocsvcv3.ProcessingRequest {
	return &extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HttpHeaders{Headers: makeHeaderMap(hdrs)},
		},
	}
}

func makeHeaderMap(hdrs map[string]string) *corev3.HeaderMap {
	list := make([]*corev3.HeaderValue, 0, len(hdrs))
	for k, v := range hdrs {
		list = append(list, &corev3.HeaderValue{Key: k, Value: v})
	}

	return &corev3.HeaderMap{Headers: list}
}

func findSetHeader(m *extprocsvcv3.HeaderMutation, key string) string {
	for _, opt := range m.GetSetHeaders() {
		if strings.EqualFold(opt.GetHeader().GetKey(), key) {
			return opt.GetHeader().GetValue()
		}
	}

	return ""
}

func mustGzip(t *testing.T, raw []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}

	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	return buf.Bytes()
}
