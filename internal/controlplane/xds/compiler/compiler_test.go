package compiler

import (
	"strings"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func TestCompileV2NativeModelAndFixes(t *testing.T) {
	t.Parallel()

	snap := resource.Snapshot{
		Cluster:  gateway.DefaultCluster,
		Revision: 42,
		Credentials: []resource.Credential{{
			Meta:    resource.ResourceMeta{Namespace: "default", Name: "openai-key", Version: 1},
			Type:    resource.CredentialTypeAPIKey,
			Payload: &resource.CredentialPayload{APIKey: "sk-ant-upstream:secret"},
		}},
		Gateways: []resource.Gateway{{
			Meta: resource.ResourceMeta{Namespace: "default", Name: "edge", Version: 1},
			Listeners: []resource.Listener{{
				Name:     "http",
				Protocol: resource.ProtocolHTTP,
				Port:     8080,
			}},
			Plugins: []resource.PluginBinding{{
				Name:    "gw-waf",
				Runtime: resource.PluginRuntimeWasm,
				Enabled: true,
				Config:  []byte(`{"wasmPath":"/opt/wasm/waf.wasm"}`),
			}},
		}},
		Backends: []resource.Backend{
			{
				Meta:            resource.ResourceMeta{Namespace: "default", Name: "web-a", Version: 1},
				UpstreamNetwork: resource.UpstreamNetwork{Endpoints: []resource.Endpoint{{Address: "10.0.0.10", Port: 80, Weight: 1}}},
			},
			{
				Meta:            resource.ResourceMeta{Namespace: "default", Name: "web-b", Version: 1},
				UpstreamNetwork: resource.UpstreamNetwork{Endpoints: []resource.Endpoint{{Address: "10.0.0.11", Port: 80, Weight: 1}}},
			},
		},
		AIBackends: []resource.AIBackend{{
			Meta:     resource.ResourceMeta{Namespace: "default", Name: "openai", Version: 1},
			Provider: gateway.AIProviderOpenAI,
			UpstreamNetwork: resource.UpstreamNetwork{
				Endpoints: []resource.Endpoint{{Address: "api.openai.com", Port: 443, Weight: 1}},
				TLS:       &resource.UpstreamTLS{},
			},
			Auth: &resource.UpstreamAuth{Type: resource.UpstreamAuthTypeAPIKey, Credential: "openai-key"},
		}},
		HTTPRoutes: []resource.HTTPRoute{
			{
				Meta:        resource.ResourceMeta{Namespace: "default", Name: "fast-passthrough", Version: 1},
				GatewayRefs: []resource.GatewayRef{{Gateway: "edge", Listener: "http"}},
				Rules: []resource.HTTPRouteRule{{
					Matches: []resource.HTTPRouteMatch{{Path: &resource.PathMatch{Type: resource.PathMatchPrefix, Value: "/public"}}},
					Targets: []resource.HTTPTarget{{Backend: "web-a", Weight: 80}, {Backend: "web-b", Weight: 20}},
				}},
			},
			{
				Meta:        resource.ResourceMeta{Namespace: "default", Name: "limited-api", Version: 1},
				GatewayRefs: []resource.GatewayRef{{Gateway: "edge", Listener: "http"}},
				RateLimit: &resource.RateLimitConfig{
					FailureMode: resource.FailureModeFailOpen,
					Rules: []resource.RateLimitRule{{
						Name:   "rpm",
						Metric: resource.RateLimitMetricRequests,
						Window: resource.RateLimitWindowMinute,
						Limit:  100,
					}},
				},
				Rules: []resource.HTTPRouteRule{{
					Matches: []resource.HTTPRouteMatch{{Path: &resource.PathMatch{Type: resource.PathMatchPrefix, Value: "/api"}}},
					Targets: []resource.HTTPTarget{{Backend: "web-a", Weight: 1}},
				}},
			},
		},
		ModelRoutes: []resource.ModelRoute{{
			Meta:        resource.ResourceMeta{Namespace: "default", Name: "chat", Version: 1},
			GatewayRefs: []resource.GatewayRef{{Gateway: "edge", Listener: "http"}},
			Rules: []resource.ModelRouteRule{{
				Models:  []string{"gpt-4o"},
				Targets: []resource.ModelTarget{{Backend: "openai", ModelOverride: "gpt-4o-2024-11-20", Weight: 1}},
			}},
		}},
		Consumers: []resource.Consumer{{
			Meta:        resource.ResourceMeta{Namespace: "default", Name: "alice", Version: 1},
			UID:         "uid-alice",
			DisplayName: "Alice",
		}},
		ConsumerKeys: []resource.ConsumerKey{{
			Meta:      resource.ResourceMeta{Namespace: "default", Name: "alice-k1", Version: 1},
			Consumer:  "alice",
			Enabled:   true,
			KeyPrefix: "sk-ig-123456",
			KeyHash:   strings.Repeat("a", 64),
		}},
		BlockedAccounts: []resource.BlockedAccount{{
			Namespace: "default",
			Principal: "evil-user",
			Reason:    "credential stuffing",
		}},
	}

	compiled, err := Compile(snap, Options{
		EdgeSyncSocket: "/run/ingate/edge/edge-sync.sock",
		EdgeALSSocket:  "/run/ingate/edge/edge-als.sock",
		AISocket:       "/run/ingate/ai/ai.sock",
		AIEgressSocket: "/run/ingate/egress/egress.sock",
	})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	// 1. 验证 EdgeResources 绝对不包含上游凭据，且包含 HTTPRoutePolicy 与 BlockedAccount。
	if _, ok := compiled.AIResources["authentication/default/openai-key"]; !ok {
		t.Fatal("expected AIResources to include upstream authentication secret")
	}

	for name := range compiled.EdgeResources {
		if strings.HasPrefix(name, "authentication/") {
			t.Fatalf("EdgeResources leaked upstream secret %q", name)
		}
	}

	if _, ok := compiled.EdgeResources["http-route-policy/default/limited-api"]; !ok {
		t.Fatal("expected EdgeResources to include http-route-policy/default/limited-api")
	}

	if _, ok := compiled.EdgeResources["blocked-account/default/evil-user"]; !ok {
		t.Fatal("expected EdgeResources to include blocked-account/default/evil-user")
	}

	// 2. 验证 hostName 带 gateway/ 前缀，accesslog.HostNamespace / RouteNamespace 正确归属。
	routes := compiled.Envoy.GetResources(resourcev3.RouteType)
	rc := routes["route/8080"].(*routev3.RouteConfiguration)
	vhName := rc.VirtualHosts[0].Name
	if vhName != "gateway/default/edge/http" {
		t.Fatalf("VirtualHost name = %q, want gateway/default/edge/http", vhName)
	}

	if gotNS := accesslog.HostNamespace(vhName); gotNS != "default" {
		t.Fatalf("accesslog.HostNamespace(%q) = %q, want default", vhName, gotNS)
	}

	// 3. 验证 HTTPRoute WeightedClusters、直通禁 ext_proc、限流路由通过 GrpcInitialMetadata 传递可信元数据。
	var foundPassthrough, foundLimited, foundModelIngress bool
	for _, r := range rc.VirtualHosts[0].Routes {
		switch {
		case strings.HasPrefix(r.Name, "ai/ingress/"):
			foundModelIngress = true
			if gotNS := accesslog.RouteNamespace(r.Name); gotNS != "default" {
				t.Errorf("accesslog.RouteNamespace(%q) = %q, want default", r.Name, gotNS)
			}
		case strings.HasPrefix(r.Name, "default/fast-passthrough/"):
			foundPassthrough = true
			wc := r.GetRoute().GetWeightedClusters()
			if wc == nil || len(wc.Clusters) != 2 {
				t.Fatalf("passthrough route expected 2 weighted clusters, got %+v", r.GetRoute())
			}

			var override extprocv3.ExtProcPerRoute
			if err := r.TypedPerFilterConfig[extProcFilter].UnmarshalTo(&override); err != nil {
				t.Fatalf("unmarshal ExtProcPerRoute: %v", err)
			}

			if !override.GetDisabled() {
				t.Fatal("passthrough route should disable ext_proc")
			}
		case strings.HasPrefix(r.Name, "default/limited-api/"):
			foundLimited = true
			var override extprocv3.ExtProcPerRoute
			if err := r.TypedPerFilterConfig[extProcFilter].UnmarshalTo(&override); err != nil {
				t.Fatalf("unmarshal limited ExtProcPerRoute: %v", err)
			}

			meta := override.GetOverrides().GetGrpcInitialMetadata()
			if len(meta) != 2 || meta[0].Key != gateway.ExtProcMetaNamespace || meta[0].Value != "default" ||
				meta[1].Key != gateway.ExtProcMetaRouteName || meta[1].Value != "limited-api" {
				t.Fatalf("limited route ext_proc GrpcInitialMetadata = %+v", meta)
			}
		}
	}

	if !foundPassthrough || !foundLimited || !foundModelIngress {
		t.Fatalf("missing routes: passthrough=%v limited=%v modelIngress=%v", foundPassthrough, foundLimited, foundModelIngress)
	}

	// 4. 验证 AIBackend 编译为 LOGICAL_DNS + respect_dns_ttl + CircuitBreakers 且按后端身份命名。
	clusters := compiled.Envoy.GetResources(resourcev3.ClusterType)
	aiCluster, ok := clusters["aibackend/default/openai"].(*clusterv3.Cluster)
	if !ok {
		t.Fatal("expected cluster aibackend/default/openai")
	}

	if aiCluster.GetType() != clusterv3.Cluster_LOGICAL_DNS || !aiCluster.GetRespectDnsTtl() { //nolint:staticcheck // 校验 Envoy LOGICAL_DNS 标准字段。
		t.Errorf("SaaS AIBackend cluster = (type=%v, respectTTL=%v), want LOGICAL_DNS + true", aiCluster.GetType(), aiCluster.GetRespectDnsTtl()) //nolint:staticcheck // 校验 Envoy LOGICAL_DNS 标准字段。
	}

	if aiCluster.GetCircuitBreakers() == nil || len(aiCluster.GetCircuitBreakers().GetThresholds()) == 0 {
		t.Error("expected explicit CircuitBreakers on upstream cluster")
	}

	// 5. 验证 Gateway 级 Wasm 插件挂载与 egress.sock 禁 ALS。
	listeners := compiled.Envoy.GetResources(resourcev3.ListenerType)
	pubL := listeners["listener/8080"].(*listenerv3.Listener)
	var pubHCM hcmv3.HttpConnectionManager
	if err := proto.Unmarshal(pubL.FilterChains[0].Filters[0].GetTypedConfig().GetValue(), &pubHCM); err != nil {
		t.Fatalf("unmarshal public HCM: %v", err)
	}

	foundWasm := false
	for _, f := range pubHCM.HttpFilters {
		if f.Name == wasmFilterName+".gw-waf" {
			foundWasm = true
		}
	}

	if !foundWasm {
		t.Error("expected gateway-level wasm filter gw-waf on listener/8080")
	}

	egressL := listeners[aiEgressName].(*listenerv3.Listener)
	var egressHCM hcmv3.HttpConnectionManager
	if err := proto.Unmarshal(egressL.FilterChains[0].Filters[0].GetTypedConfig().GetValue(), &egressHCM); err != nil {
		t.Fatalf("unmarshal egress HCM: %v", err)
	}

	if len(egressHCM.AccessLog) != 0 {
		t.Fatalf("egress.sock must disable Envoy ALS, got %d access logs", len(egressHCM.AccessLog))
	}
}

func TestCompileRejectsPortProtocolAndHostnameCollisions(t *testing.T) {
	t.Parallel()

	mixed := resource.Snapshot{
		Gateways: []resource.Gateway{
			{
				Meta:      resource.ResourceMeta{Namespace: "default", Name: "gw-a"},
				Listeners: []resource.Listener{{Name: "http", Protocol: resource.ProtocolHTTP, Port: 8080}},
			},
			{
				Meta:      resource.ResourceMeta{Namespace: "default", Name: "gw-b"},
				Listeners: []resource.Listener{{Name: "https", Protocol: resource.ProtocolHTTPS, Port: 8080, TLS: &resource.ListenerTLS{Credential: "cert"}}},
			},
		},
	}
	if _, err := Compile(mixed, Options{}); err == nil || !strings.Contains(err.Error(), "conflicts with existing protocol") {
		t.Errorf("Compile(mixed HTTP/HTTPS same port) = %v, want protocol conflict error", err)
	}

	dupHost := resource.Snapshot{
		Gateways: []resource.Gateway{
			{
				Meta:      resource.ResourceMeta{Namespace: "default", Name: "gw-a"},
				Listeners: []resource.Listener{{Name: "http", Protocol: resource.ProtocolHTTP, Port: 8080, Hostname: "api.example.com"}},
			},
			{
				Meta:      resource.ResourceMeta{Namespace: "default", Name: "gw-b"},
				Listeners: []resource.Listener{{Name: "http", Protocol: resource.ProtocolHTTP, Port: 8080, Hostname: "API.EXAMPLE.COM"}},
			},
		},
	}
	if _, err := Compile(dupHost, Options{}); err == nil || !strings.Contains(err.Error(), "duplicate binding") {
		t.Errorf("Compile(duplicate port+hostname) = %v, want duplicate binding error", err)
	}
}
