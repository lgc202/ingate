// Package integration 提供 Ingate V2 控制面与数据面跨组件联调测试（基于 bufconn，无外部基础设施依赖）。
package integration

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lgc202/ingate/internal/controlplane"
	"github.com/lgc202/ingate/internal/controlplane/analyzer"
	xdscompiler "github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	xdsreconciler "github.com/lgc202/ingate/internal/controlplane/xds/reconciler"
	xdsserver "github.com/lgc202/ingate/internal/controlplane/xds/server"
	"github.com/lgc202/ingate/internal/dataplane/ai"
	"github.com/lgc202/ingate/internal/dataplane/ai/bridge"
	"github.com/lgc202/ingate/internal/dataplane/edge"
	"github.com/lgc202/ingate/internal/dataplane/edge/extproc"
	"github.com/lgc202/ingate/internal/dataplane/edge/policy"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	rlmem "github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
	"github.com/lgc202/ingate/internal/pkg/session"
	sessionmem "github.com/lgc202/ingate/internal/pkg/session/memory"
)

func TestV2ControlPlaneToDataPlaneEndToEnd(t *testing.T) {
	t.Setenv("INGATE_INT_OPENAI_KEY", "sk-integration-secret")

	yamlFile := filepath.Join(t.TempDir(), "ingate.yaml")
	yamlContent := `
namespaces:
  - name: default
credentials:
  - meta:
      namespace: default
      name: openai-cred
    type: api_key
    apiKeyRef: env://INGATE_INT_OPENAI_KEY
gateways:
  - meta:
      namespace: default
      name: edge
    listeners:
      - name: http
        port: 8080
        protocol: http
backends:
  - meta:
      namespace: default
      name: portal-svc
    endpoints:
      - address: 10.0.0.10
        port: 8080
        weight: 1
aiBackends:
  - meta:
      namespace: default
      name: openai
    provider: openai
    endpoints:
      - address: api.openai.com
        port: 443
        weight: 1
    tls:
      sni: api.openai.com
    auth:
      type: api_key
      credential: openai-cred
httpRoutes:
  - meta:
      namespace: default
      name: portal-route
    gatewayRefs:
      - gateway: edge
        listener: http
    rules:
      - matches:
          - path:
              type: prefix
              value: /api
        targets:
          - backend: portal-svc
            weight: 1
    rateLimit:
      failureMode: fail_open
      rules:
        - name: rpm
          metric: requests
          window: minute
          limit: 2
modelRoutes:
  - meta:
      namespace: default
      name: chat
    gatewayRefs:
      - gateway: edge
        listener: http
    rules:
      - targets:
          - backend: openai
consumers:
  - meta:
      namespace: default
      name: alice
    uid: uid-alice
    displayName: Alice
    rateLimit:
      failureMode: fail_open
      rules:
        - name: tpm
          metric: tokens
          window: minute
          limit: 1000
consumerKeys:
  - meta:
      namespace: default
      name: alice-key
    displayName: Alice Primary
    consumer: alice
    enabled: true
    keyPrefix: sk-ig-test12
    keyHash: ` + strings.Repeat("b", 64) + `
accountRules:
  - meta:
      namespace: default
      name: portal-auth
    host: portal.example.com
    loginPath: /api/login
    principalSource: session_cookie
    extractorKey: SID
    loginAccountField: username
    sessionCookieName: SID
    sessionTtlSeconds: 600
    enabled: true
blockedAccounts:
  - namespace: default
    principal: mallory
    reason: abuse
modelPricings:
  - meta:
      namespace: default
      name: gpt-4o
    provider: openai
    model: gpt-4o
    inputPerMillionMicros: 2500000
    cachedInputPerMillionMicros: 1250000
    outputPerMillionMicros: 10000000
budgetPolicies:
  - meta:
      namespace: default
      name: alice-monthly
    consumer: alice
    monthlyLimitMicros: 100000
    hardLimit: true
    alertThresholdPct: 80
    enabled: true
`
	if err := os.WriteFile(yamlFile, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write YAML fixture: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. 启动控制面：YAMLSource -> Reconciler -> xds/server.Publisher + ControlService (bufconn)。
	pub := xdsserver.NewPublisher(xdscompiler.Options{
		EdgeSyncSocket: "/run/ingate/edge/edge-sync.sock",
		EdgeALSSocket:  "/run/ingate/edge/edge-als.sock",
		AISocket:       "/run/ingate/ai/ai.sock",
		AIEgressSocket: "/run/ingate/egress/egress.sock",
	})
	ctrlSvc := xdsserver.NewControlService(xdsserver.ControlServiceOptions{Publisher: pub})

	yamlSrc, err := xdsreconciler.NewYAMLSource(yamlFile)
	if err != nil {
		t.Fatalf("NewYAMLSource() error = %v", err)
	}

	rec, err := xdsreconciler.New(xdsreconciler.Options{
		Cluster:          gateway.DefaultCluster,
		Source:           yamlSrc,
		Publisher:        pub,
		FallbackInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("xdsreconciler.New() error = %v", err)
	}

	go func() { _ = rec.Run(ctx) }()

	xdsLis := bufconn.Listen(1 << 20)
	xdsServer := grpc.NewServer()
	xdsserver.RegisterGRPC(ctx, xdsServer, xdsserver.RegisterOptions{
		Publisher:       pub,
		ControlService:  ctrlSvc,
		AllowInsecureAI: true,
	})
	go func() { _ = xdsServer.Serve(xdsLis) }()
	defer xdsServer.Stop()

	dialBuf := func(lis *bufconn.Listener) *grpc.ClientConn {
		t.Helper()
		conn, dialErr := grpc.NewClient("passthrough:///bufnet",
			grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
		)
		if dialErr != nil {
			t.Fatalf("dial bufconn: %v", dialErr)
		}

		t.Cleanup(func() { _ = conn.Close() })

		return conn
	}

	xdsConn := dialBuf(xdsLis)
	adsClient := discoveryv3.NewAggregatedDiscoveryServiceClient(xdsConn)

	// 2. 启动数据面双分离快照订阅（AI 与 Edge）与控制心跳。
	aiSnap := snapshot.NewClient(adsClient, snapshot.ClientOptions{
		NodeID:  "node-ai",
		TypeURL: gateway.AIResourceType,
	})
	edgeSnap := snapshot.NewClient(adsClient, snapshot.ClientOptions{
		NodeID:  "node-edge",
		TypeURL: gateway.EdgeResourceType,
	})
	go func() { _ = aiSnap.Run(ctx) }()
	go func() { _ = edgeSnap.Run(ctx) }()

	hb := edge.NewHeartbeatRunner(edge.HeartbeatOptions{
		Client:            controlv1.NewControlServiceClient(xdsConn),
		Cluster:           gateway.DefaultCluster,
		NodeID:            "edge-1",
		Role:              "edge",
		MinNodes:          1,
		Interval:          50 * time.Millisecond,
		AppliedRevisionFn: edgeSnap.AppliedRevision,
	})
	go func() { _ = hb.Run(ctx) }()

	const compiledHost = "gateway/default/edge/http"
	if got := accesslog.HostNamespace(compiledHost); got != "default" {
		t.Fatalf("accesslog.HostNamespace(%q) = %q, want default", compiledHost, got)
	}

	// 等待控制面发布以及 AI 与 Edge 快照均收敛就绪。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pub.CheckReady() == nil {
			aiState, aiOK := aiSnap.Snapshot()
			edgeState, edgeOK := edgeSnap.Snapshot()
			if aiOK && edgeOK && len(ctrlSvc.SnapshotNodes()) > 0 {
				_, hasRule := edgeState.MatchAccountRule("default", "portal.example.com")
				_, hasRoutePol := edgeState.LookupHTTPRoutePolicy("default", "portal-route")
				if hasRule && hasRoutePol && edgeState.IsAccountBlocked("default", "mallory", time.Now().UTC()) {
					if _, err := aiState.ResolveModel(snapshot.Entry{Port: 8080, HostName: compiledHost}, "gpt-4o", snapshot.ConsumerCredentials{}, time.Now().UTC()); err == nil {
						break
					}
				}
			}
		}

		time.Sleep(20 * time.Millisecond)
	}

	if err := pub.CheckReady(); err != nil {
		t.Fatalf("control plane publisher not ready: %v", err)
	}

	aiState, aiOK := aiSnap.Snapshot()
	if !aiOK {
		t.Fatal("timed out waiting for AI snapshot convergence")
	}

	if _, edgeOK := edgeSnap.Snapshot(); !edgeOK {
		t.Fatal("timed out waiting for Edge snapshot convergence")
	}

	if got := hb.ActiveEdgeCount(); got != 1 {
		t.Fatalf("ActiveEdgeCount() = %d, want 1", got)
	}

	// 验证 AI 快照可成功解析模型路由并注入上游凭据。
	res, err := aiState.ResolveModel(snapshot.Entry{Port: 8080, HostName: compiledHost}, "gpt-4o", snapshot.ConsumerCredentials{}, time.Now().UTC())
	if err != nil {
		t.Fatalf("ResolveModel() error = %v", err)
	}

	if len(res.Targets) != 1 || res.Targets[0].Name != "default/openai" || res.Targets[0].DirectHost != "api.openai.com" {
		t.Fatalf("ResolveModel() targets = %+v, want default/openai with directHost=api.openai.com", res.Targets)
	}

	// 3. 验证 ai/bridge -> edge/policy 两阶段 Token 预扣、结算与 FinOps 预算热路径全链路贯通。
	edgeLis := bufconn.Listen(1 << 20)
	policySvc, err := policy.NewService(rlmem.New(), policy.WithSnapshots(edgeSnap))
	if err != nil {
		t.Fatalf("policy.NewService() error = %v", err)
	}

	sessions := sessionmem.New(1024)
	edgeGRPC := grpc.NewServer()
	policyv1.RegisterRateLimitServiceServer(edgeGRPC, policySvc)
	extProcSrv := extproc.NewServer(edgeSnap, policySvc, extproc.WithSessionStore(sessions))
	extprocsvcv3.RegisterExternalProcessorServer(edgeGRPC, extProcSrv)
	go func() { _ = edgeGRPC.Serve(edgeLis) }()
	defer edgeGRPC.Stop()

	edgeConn := dialBuf(edgeLis)
	rlBridge := bridge.NewClient(policyv1.NewRateLimitServiceClient(edgeConn), time.Second, nil)

	rlCtx := snapshot.RateLimitContext{
		Namespace:   "default",
		RouteName:   "chat",
		ConsumerUID: "uid-alice",
		ConsumerLimit: &snapshot.RateLimit{
			Rules: []snapshot.RateLimitRule{{
				Name:   "tpm",
				Metric: snapshot.RateLimitMetricTokens,
				Window: snapshot.RateLimitWindowMinute,
				Limit:  1000,
			}},
		},
	}

	dec := rlBridge.CheckWithReserve(ctx, bridge.ScopeModelRoute, rlCtx, 600, "req-e2e-1")
	if !dec.Allowed || dec.ReservedTokens != 600 {
		t.Fatalf("CheckWithReserve() = allowed:%v reserved:%d, want true and 600", dec.Allowed, dec.ReservedTokens)
	}

	// 并发超出剩余 400 额度应被拒绝。
	dec2 := rlBridge.CheckWithReserve(ctx, bridge.ScopeModelRoute, rlCtx, 500, "req-e2e-2")
	if dec2.Allowed {
		t.Fatal("second CheckWithReserve(500) allowed while 600/1000 reserved, want denied")
	}

	// 客户端断连模拟（传入已取消的 ctx），ReconcileTokens 仍应以 context.WithoutCancel 退还 500 tokens。
	canceledCtx, cancelReq := context.WithCancel(ctx)
	cancelReq()
	rlBridge.ReconcileTokens(canceledCtx, "req-e2e-1", dec.AdmittedAt, 100, 600, rlCtx)

	// 退还后 500 tokens 申请应放行。
	dec3 := rlBridge.CheckWithReserve(ctx, bridge.ScopeModelRoute, rlCtx, 500, "req-e2e-3")
	if !dec3.Allowed {
		t.Fatalf("CheckWithReserve(500) after WithoutCancel refund denied (%q), want allowed", dec3.DeniedRule)
	}

	// 4. 验证经 Delta ADS 下发的 AccountRule + BlockedAccount + HTTPRoutePolicy -> ext_proc 全闭环。
	epClient := extprocsvcv3.NewExternalProcessorClient(edgeConn)
	routeCtx := metadata.NewOutgoingContext(ctx, metadata.Pairs(
		gateway.ExtProcMetaNamespace, "default",
		gateway.ExtProcMetaRouteName, "portal-route",
	))
	loginStream, err := epClient.Process(routeCtx)
	if err != nil {
		t.Fatalf("open ext_proc login stream: %v", err)
	}

	if err := loginStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":authority", Value: "portal.example.com"},
					{Key: ":path", Value: "/api/login"},
					{Key: ":method", Value: "POST"},
				}},
			},
		},
	}); err != nil {
		t.Fatalf("send login headers: %v", err)
	}

	loginHdrResp, err := loginStream.Recv()
	if err != nil || loginHdrResp.GetModeOverride() == nil {
		t.Fatalf("login headers resp = (%+v, %v), want ModeOverride", loginHdrResp, err)
	}

	_ = loginStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestBody{
			RequestBody: &extprocsvcv3.HttpBody{Body: []byte(`{"username":"alice"}`)},
		},
	})
	_, _ = loginStream.Recv()

	_ = loginStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_ResponseHeaders{
			ResponseHeaders: &extprocsvcv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":status", Value: "200"},
					{Key: "set-cookie", Value: "SID=e2e-opaque-cookie; HttpOnly"},
				}},
			},
		},
	})
	_, _ = loginStream.Recv()

	_ = loginStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_ResponseBody{
			ResponseBody: &extprocsvcv3.HttpBody{Body: []byte(`{"status":"ok"}`)},
		},
	})
	_, _ = loginStream.Recv()
	_ = loginStream.CloseSend()

	bizStream, err := epClient.Process(routeCtx)
	if err != nil {
		t.Fatalf("open ext_proc biz stream: %v", err)
	}

	_ = bizStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":authority", Value: "portal.example.com"},
					{Key: ":path", Value: "/api/orders/123"},
					{Key: "cookie", Value: "SID=e2e-opaque-cookie"},
				}},
			},
		},
	})
	bizResp, err := bizStream.Recv()
	if err != nil {
		t.Fatalf("recv biz ext_proc resp: %v", err)
	}

	_ = bizStream.CloseSend()

	foundPrincipal := ""
	for _, h := range bizResp.GetRequestHeaders().GetResponse().GetHeaderMutation().GetSetHeaders() {
		if h.GetHeader().GetKey() == gateway.PrincipalHeader {
			foundPrincipal = h.GetHeader().GetValue()
		}
	}

	if foundPrincipal != "alice" {
		t.Fatalf("ext_proc recognized principal = %q, want alice", foundPrincipal)
	}

	// 第三次命中 portal-route（rpm=2）：必须触发 HTTPRoutePolicy 429 限流。
	limitStream, err := epClient.Process(routeCtx)
	if err != nil {
		t.Fatalf("open ext_proc rate-limit stream: %v", err)
	}

	_ = limitStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":authority", Value: "portal.example.com"},
					{Key: ":path", Value: "/api/orders/124"},
				}},
			},
		},
	})
	limitResp, err := limitStream.Recv()
	if err != nil {
		t.Fatalf("recv rate-limit ext_proc resp: %v", err)
	}

	_ = limitStream.CloseSend()
	if limitResp.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_TooManyRequests {
		t.Fatalf("HTTPRoutePolicy 3rd request status = %v, want 429 TooManyRequests", limitResp.GetImmediateResponse().GetStatus().GetCode())
	}

	// 独立 BlockedAccount 经 Delta ADS 生效，mallory 必须返回 403。
	_ = sessions.Put(ctx, "default", session.HashToken("mallory-tok"), session.Principal{Namespace: "default", AccountID: "mallory"}, time.Minute)
	blockStream, err := epClient.Process(ctx)
	if err != nil {
		t.Fatalf("open ext_proc blocked stream: %v", err)
	}

	_ = blockStream.Send(&extprocsvcv3.ProcessingRequest{
		Request: &extprocsvcv3.ProcessingRequest_RequestHeaders{
			RequestHeaders: &extprocsvcv3.HttpHeaders{
				Headers: &corev3.HeaderMap{Headers: []*corev3.HeaderValue{
					{Key: ":authority", Value: "portal.example.com"},
					{Key: ":path", Value: "/api/orders/125"},
					{Key: "cookie", Value: "SID=mallory-tok"},
				}},
			},
		},
	})
	blockResp, err := blockStream.Recv()
	if err != nil {
		t.Fatalf("recv blocked ext_proc resp: %v", err)
	}

	_ = blockStream.CloseSend()
	if blockResp.GetImmediateResponse().GetStatus().GetCode() != typev3.StatusCode_Forbidden {
		t.Fatalf("BlockedAccount status = %v, want 403 Forbidden", blockResp.GetImmediateResponse().GetStatus().GetCode())
	}

	// 5. 验证经 Delta ADS 下发的 ModelPricing + BudgetPolicy 通过 ai/bridge -> edge/policy 热路径自动扣费与硬阻断。
	now := time.Now().UTC()
	rlBridge.ReconcileUsage(ctx, "req-finops-1", now, 13_500, 0, snapshot.RateLimitContext{
		Namespace:    "default",
		ConsumerName: "alice",
	}, bridge.TokenUsageBilling{
		Namespace:    "default",
		ConsumerName: "alice",
		Provider:     "openai",
		Model:        "gpt-4o",
		InputTokens:  4_000,
		OutputTokens: 9_500,
	})

	budgetDec := rlBridge.CheckWithReserve(ctx, bridge.ScopeModelRoute, snapshot.RateLimitContext{
		Namespace:    "default",
		ConsumerName: "alice",
	}, 0, "req-finops-2")
	if budgetDec.Allowed || budgetDec.DeniedRule != "budget:alice-monthly" {
		t.Fatalf("FinOps hot-path CheckWithReserve() = %+v, want denied by budget:alice-monthly", budgetDec)
	}

	// 6. 验证控制面 analyzer 有界聚类识别登录接口与账号画像。
	var discoveredAssets []analyzer.APIAsset
	an := analyzer.New(analyzer.Options{
		MaxPathSlots: 100,
		OnFlush: func(_ context.Context, assets []analyzer.APIAsset, _ []analyzer.AccountProfile) error {
			discoveredAssets = append(discoveredAssets, assets...)
			return nil
		},
	})
	if err := an.ProcessBatch(ctx, []analyzer.Event{
		{Namespace: "default", Host: "portal.example.com", Method: "POST", Path: "/api/login", StatusCode: 200, Principal: "alice", OccurredAt: now},
		{Namespace: "default", Host: "portal.example.com", Method: "GET", Path: "/api/orders/999", StatusCode: 200, Principal: "alice", OccurredAt: now},
	}); err != nil {
		t.Fatalf("analyzer.ProcessBatch() error = %v", err)
	}

	if an.SnapshotStats().SuspectedLogins != 1 || len(discoveredAssets) != 2 {
		t.Fatalf("analyzer stats=%+v assets=%d, want 1 suspected login and 2 normalized assets", an.SnapshotStats(), len(discoveredAssets))
	}
}

func TestStandaloneDeployConfigsParseCleanly(t *testing.T) {
	cpCfg, err := controlplane.LoadConfig(filepath.Join("..", "..", "deploy", "standalone", "control-plane.yaml"))
	if err != nil {
		t.Fatalf("controlplane.LoadConfig(control-plane.yaml) error = %v", err)
	}

	if err := cpCfg.Validate(false); err != nil {
		t.Fatalf("control-plane.yaml Validate() error = %v", err)
	}

	if !cpCfg.XDS.AllowInsecureAI {
		t.Fatal("standalone control-plane.yaml must explicitly enable xds.allowInsecureAI")
	}

	edgeCfg, err := edge.LoadConfig(filepath.Join("..", "..", "deploy", "standalone", "edge.yaml"))
	if err != nil {
		t.Fatalf("edge.LoadConfig(edge.yaml) error = %v", err)
	}

	if err := edgeCfg.Validate(); err != nil {
		t.Fatalf("edge.yaml Validate() error = %v", err)
	}

	if edgeCfg.RateLimit.FallbackMode != string(ratelimit.FallbackBoundedLocal) {
		t.Fatalf("edge.yaml fallbackMode = %q, want %q", edgeCfg.RateLimit.FallbackMode, ratelimit.FallbackBoundedLocal)
	}

	aiCfg, err := ai.LoadConfig(filepath.Join("..", "..", "deploy", "standalone", "ai.yaml"))
	if err != nil {
		t.Fatalf("ai.LoadConfig(ai.yaml) error = %v", err)
	}

	if err := aiCfg.Validate(); err != nil {
		t.Fatalf("ai.yaml Validate() error = %v", err)
	}
}
