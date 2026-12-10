package envoy

import (
	"net/http"
	"slices"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestAIIngressSharesHTTPListener(t *testing.T) {
	for _, order := range []string{"HTTP first", "AI first"} {
		t.Run(order, func(t *testing.T) {
			publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock")
			ai := aiFixture(t)
			aiHost := &ai.Listeners[0].Hosts[0]
			aiHost.MCPRoutes[0].Path = aidataplane.ModelListPath
			hostName := aiHost.Name
			httpConfig := dataplane.Config{Listeners: []dataplane.Listener{{Port: 8080, Hosts: []dataplane.Host{
				{Name: hostName, Hostname: "gateway.example.com", Routes: []dataplane.Route{
					{Name: "ordinary exact", PathType: dataplane.PathMatchExact, Path: "/v1/chat/completions"},
					{Name: "ordinary Responses", PathType: dataplane.PathMatchExact, Path: "/v1/responses"},
					{Name: "ordinary prefix", PathType: dataplane.PathMatchPrefix, Path: "/"},
				}},
				{Name: "gateway/team-b/other/listener/api", Hostname: "other.example.com"},
			}}}}
			httpConfig.Listeners = append(httpConfig.Listeners, dataplane.Listener{
				Port: 9090, Hosts: []dataplane.Host{{Name: hostName, Hostname: "gateway.example.com"}},
			})
			publishHTTP := func() error { return publisher.Publish(t.Context(), httpConfig) }
			publishAI := func() error { return publisher.PublishAI(t.Context(), ai) }
			steps := []func() error{publishHTTP, publishAI}
			if order == "AI first" {
				slices.Reverse(steps)
			}

			for _, publish := range steps {
				if err := publish(); err != nil {
					t.Fatalf("Publish(%s) error = %v", order, err)
				}
			}

			snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
			if err != nil {
				t.Fatalf("GetSnapshot(%s) error = %v", order, err)
			}

			if len(snapshot.GetResources(resourcev3.ListenerType)) != 3 || len(snapshot.GetResources(resourcev3.RouteType)) != 3 {
				t.Fatalf("Publish(%s) listeners/routes = %d/%d, want two shared public listeners and private egress", order, len(snapshot.GetResources(resourcev3.ListenerType)), len(snapshot.GetResources(resourcev3.RouteType)))
			}

			otherPort := snapshot.GetResources(resourcev3.RouteType)[routeName(9090)].(*routev3.RouteConfiguration)
			if len(otherPort.VirtualHosts[0].Routes) != 0 {
				t.Errorf("Publish(%s) added model routes to unbound port: %v", order, otherPort)
			}

			routes := snapshot.GetResources(resourcev3.RouteType)[routeName(8080)].(*routev3.RouteConfiguration)
			if err := routes.ValidateAll(); err != nil {
				t.Errorf("ValidateAll(merged ingress) error = %v", err)
			}

			host := routes.VirtualHosts[0]
			if len(host.Routes) != 7 || len(routes.VirtualHosts[1].Routes) != 0 {
				t.Fatalf("Publish(%s) host route counts = %d/%d, want 7/0 without cross-host entry", order, len(host.Routes), len(routes.VirtualHosts[1].Routes))
			}

			for i, operation := range []struct{ path, method string }{
				{aidataplane.ModelChatCompletionsPath, http.MethodPost},
				{aidataplane.ModelResponsesPath, http.MethodPost},
				{aidataplane.ModelListPath, http.MethodGet},
			} {
				entry := host.Routes[i]
				if entry.Match.GetPath() != operation.path || len(entry.Match.Headers) != 1 || entry.Match.Headers[0].Name != ":method" || entry.Match.Headers[0].GetStringMatch().GetExact() != operation.method {
					t.Errorf("model entry match = %v, want only exact %s %s", entry.Match, operation.method, operation.path)
				}

				if entry.GetRoute().GetCluster() != aiIngressCluster || entry.GetRoute().Timeout == nil || entry.GetRoute().Timeout.AsDuration() != 0 || entry.GetRoute().RetryPolicy != nil {
					t.Errorf("model entry(%s) action = %v, want fixed AI Proxy cluster without total timeout or retries", operation.path, entry.GetRoute())
				}

				wantHeaders := map[string]string{
					aidataplane.ListenerPortHeader:  "8080",
					aidataplane.HostNameHeader:      hostName,
					aidataplane.EntryProtocolHeader: "model",
				}
				if len(entry.RequestHeadersToAdd) != len(wantHeaders) {
					t.Fatalf("model entry(%s) headers = %v, want exactly protocol, port and host", operation.path, entry.RequestHeadersToAdd)
				}

				for _, header := range entry.RequestHeadersToAdd {
					want, exists := wantHeaders[header.Header.Key]
					if !exists || header.Header.Value != want || header.AppendAction != corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD {
						t.Errorf("model entry(%s) header = %v, want literal overwrite from %v", operation.path, header, wantHeaders)
					}
				}

				if !slices.Equal(entry.RequestHeadersToRemove, []string{aidataplane.TargetHeader, accesslog.StartTimeHeader}) {
					t.Errorf("model entry(%s) removed headers = %v, want client target and untrusted log time removed", operation.path, entry.RequestHeadersToRemove)
				}
			}

			mcpEntry := host.Routes[3]
			if mcpEntry.Match.GetPath() != aidataplane.ModelListPath || len(mcpEntry.Match.Headers) != 0 || mcpEntry.Name == host.Routes[2].Name {
				t.Errorf("MCP entry = %v, want separate exact %s after the model GET", mcpEntry, aidataplane.ModelListPath)
			}

			if mcpEntry.GetRoute().GetCluster() != aiIngressCluster || mcpEntry.GetRoute().Timeout == nil || mcpEntry.GetRoute().Timeout.AsDuration() != 0 {
				t.Errorf("MCP entry action = %v, want fixed AI Proxy cluster without total timeout", mcpEntry.GetRoute())
			}

			if !slices.Equal(mcpEntry.RequestHeadersToRemove, []string{aidataplane.TargetHeader, accesslog.StartTimeHeader}) {
				t.Errorf("MCP entry removed headers = %v, want client target and log time removed", mcpEntry.RequestHeadersToRemove)
			}

			if host.Routes[4].Name != "ordinary exact" || host.Routes[5].Name != "ordinary Responses" || host.Routes[6].Name != "ordinary prefix" {
				t.Errorf("model entry changed ordinary route order: %v", host.Routes)
			}

			cluster := snapshot.GetResources(resourcev3.ClusterType)[aiIngressCluster].(*clusterv3.Cluster)
			pipe := cluster.LoadAssignment.Endpoints[0].LbEndpoints[0].GetEndpoint().Address.GetPipe()
			if cluster.GetType() != clusterv3.Cluster_STATIC || pipe.GetPath() != "/run/ingate/ingress.sock" {
				t.Errorf("model entry cluster = %v, want fixed Unix upstream", cluster)
			}

			before := proto.Clone(routes)

			if err := publishHTTP(); err != nil {
				t.Fatalf("Publish(repeated HTTP) error = %v", err)
			}

			repeated, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
			if err != nil {
				t.Fatalf("GetSnapshot(repeated HTTP) error = %v", err)
			}

			currentRoutes := repeated.GetResources(resourcev3.RouteType)[routeName(8080)].(*routev3.RouteConfiguration)
			if !proto.Equal(before, currentRoutes) {
				t.Errorf("Publish(repeated HTTP) duplicated or changed model routes: %v", currentRoutes)
			}

			ai.Listeners[0].Hosts[0].ModelRoutes = []aidataplane.ModelRoute{}
			if err := publishAI(); err != nil {
				t.Fatalf("PublishAI(MCP only) error = %v", err)
			}

			revoked, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
			if err != nil {
				t.Fatalf("GetSnapshot(revoked model) error = %v", err)
			}

			ordinary := revoked.GetResources(resourcev3.RouteType)[routeName(8080)].(*routev3.RouteConfiguration)
			if len(ordinary.VirtualHosts[0].Routes) != 4 || ordinary.VirtualHosts[0].Routes[0].Name != mcpEntry.Name || len(revoked.GetResources(resourcev3.ClusterType)) != 2 {
				t.Errorf("PublishAI(MCP only) retained model ingress or lost HTTP routes: %v", ordinary)
			}

			if !proto.Equal(before, routes) {
				t.Error("Publish mutated the previously installed public routes")
			}
		})
	}
}

func TestAIIngressRequiresSocket(t *testing.T) {
	config := aiFixture(t)

	_, err := buildAIResources(config, "", "/run/ingate/egress.sock")
	if err == nil {
		t.Error("buildAIResources() accepted AI routes without an ingress socket")
	}
}

func TestBuildAIResourcesDeduplicatesMCPEntryPaths(t *testing.T) {
	config := aiFixture(t)
	host := &config.Listeners[0].Hosts[0]
	second := host.MCPRoutes[0]
	second.Name = "team-a/tools-other"
	host.MCPRoutes = append(host.MCPRoutes, second)

	entry := ingressForHost(*host)
	if !slices.Equal(entry.mcp, []string{"/mcp"}) {
		t.Errorf("ingressForHost(duplicate MCP paths) = %v, want one exact /mcp route", entry)
	}
}
