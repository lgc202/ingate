package envoy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	streamv3 "github.com/envoyproxy/go-control-plane/pkg/server/stream/v3"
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
			if len(host.Routes) != 8 || len(routes.VirtualHosts[1].Routes) != 0 {
				t.Fatalf("Publish(%s) host route counts = %d/%d, want 8/0 without cross-host entry", order, len(host.Routes), len(routes.VirtualHosts[1].Routes))
			}

			for i, operation := range []struct{ path, method string }{
				{aidataplane.ModelChatCompletionsPath, http.MethodPost},
				{aidataplane.ModelResponsesPath, http.MethodPost},
				{aidataplane.ModelMessagesPath, http.MethodPost},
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

			mcpEntry := host.Routes[4]
			if mcpEntry.Match.GetPath() != aidataplane.ModelListPath || len(mcpEntry.Match.Headers) != 0 || mcpEntry.Name == host.Routes[3].Name {
				t.Errorf("MCP entry = %v, want separate exact %s after the model GET", mcpEntry, aidataplane.ModelListPath)
			}

			if mcpEntry.GetRoute().GetCluster() != aiIngressCluster || mcpEntry.GetRoute().Timeout == nil || mcpEntry.GetRoute().Timeout.AsDuration() != 0 {
				t.Errorf("MCP entry action = %v, want fixed AI Proxy cluster without total timeout", mcpEntry.GetRoute())
			}

			if !slices.Equal(mcpEntry.RequestHeadersToRemove, []string{aidataplane.TargetHeader, accesslog.StartTimeHeader}) {
				t.Errorf("MCP entry removed headers = %v, want client target and log time removed", mcpEntry.RequestHeadersToRemove)
			}

			if host.Routes[5].Name != "ordinary exact" || host.Routes[6].Name != "ordinary Responses" || host.Routes[7].Name != "ordinary prefix" {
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

func TestBuildAIResources(t *testing.T) {
	config := aiFixture(t)
	before := config.NetworkBackends[0].Endpoints[0]
	target, err := aidataplane.ModelTargetName(config.Backends[0], config.NetworkBackends[0])
	if err != nil {
		t.Fatalf("ModelTargetName(golden) error = %v", err)
	}

	mcpTarget, err := aidataplane.MCPTargetName(config.NetworkBackends[1])
	if err != nil {
		t.Fatalf("MCPTargetName(golden) error = %v", err)
	}

	resources, err := buildAIResources(config, "/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	if err != nil {
		t.Fatalf("buildAIResources(golden) error = %v", err)
	}

	if len(resources.listeners) != 1 || len(resources.routes) != 1 || len(resources.clusters) != 3 || len(resources.endpoints) != 0 {
		t.Fatalf("buildAIResources(golden) counts = %d/%d/%d/%d, want one egress listener and route with ingress, model and MCP DNS clusters", len(resources.listeners), len(resources.routes), len(resources.clusters), len(resources.endpoints))
	}

	pipe := resources.listeners[0].Address.GetPipe()
	if pipe == nil || pipe.Path != "/run/ingate/egress.sock" || pipe.Mode != 0o660 {
		t.Errorf("buildAIResources() address = %v, want a group-accessible configured UDS", resources.listeners[0].Address)
	}

	routes := resources.routes[0].VirtualHosts[0].Routes
	if len(routes) != 3 {
		t.Fatalf("buildAIResources() route count = %d, want model, MCP and rejection", len(routes))
	}

	selected := routes[0]
	if selected.Match.Headers[0].Name != aidataplane.TargetHeader || selected.Match.Headers[0].GetStringMatch().GetExact() != target {
		t.Errorf("buildAIResources() target match = %v, want exact %q", selected.Match.Headers, target)
	}

	if selected.Match.Headers[1].Name != ":method" || selected.Match.Headers[1].GetStringMatch().GetExact() != "POST" {
		t.Errorf("buildAIResources() operation match = %v, want POST", selected.Match.Headers)
	}

	action := selected.GetRoute()
	if action.GetCluster() != clusterName(config.NetworkBackends[0].Name) || action.GetClusterHeader() != "" || !action.GetAutoHostRewrite().GetValue() {
		t.Errorf("buildAIResources() action = %v, want static selected cluster and endpoint Host rewrite", action)
	}

	if action.Timeout == nil || action.Timeout.AsDuration() != 0 || action.RetryPolicy != nil {
		t.Errorf("buildAIResources() timeout/retry = %v/%v, want no whole-response timeout or retry", action.Timeout, action.RetryPolicy)
	}

	if len(selected.RequestHeadersToRemove) != 1 || selected.RequestHeadersToRemove[0] != aidataplane.TargetHeader {
		t.Errorf("buildAIResources() header removal = %v, want private target removed before upstream", selected.RequestHeadersToRemove)
	}

	mcp := routes[1]
	if len(mcp.Match.Headers) != 2 || mcp.Match.Headers[0].GetStringMatch().GetExact() != mcpTarget || mcp.Match.Headers[1].GetStringMatch().GetExact() != "POST" {
		t.Errorf("buildAIResources() MCP match = %v, want the target header and POST", mcp.Match.Headers)
	}

	if mcp.GetRoute().GetCluster() != clusterName(config.NetworkBackends[1].Name) || !mcp.GetRoute().GetAutoHostRewrite().GetValue() {
		t.Errorf("buildAIResources() MCP action = %v, want static MCP cluster and endpoint Host rewrite", mcp.GetRoute())
	}

	if routes[2].GetDirectResponse().GetStatus() != 503 || routes[2].GetRoute() != nil {
		t.Errorf("buildAIResources() fallback = %v, want direct 503 without another backend", routes[2])
	}

	cluster := resources.clusters[1]
	if cluster.GetType() != clusterv3.Cluster_STRICT_DNS || cluster.TransportSocket != nil {
		t.Errorf("buildAIResources() cluster = %v, want Envoy DNS without unapproved TLS", cluster)
	}

	endpoint := cluster.LoadAssignment.Endpoints[0].LbEndpoints[0].GetEndpoint()
	if endpoint.Hostname != "model.internal.example:8081" {
		t.Errorf("buildAIResources() endpoint Host = %q, want backend authority", endpoint.Hostname)
	}

	mcpCluster := resources.clusters[2]
	mcpEndpoint := mcpCluster.LoadAssignment.Endpoints[0].LbEndpoints[0].GetEndpoint()
	if mcpCluster.GetType() != clusterv3.Cluster_STRICT_DNS || mcpEndpoint.Hostname != "tools.internal.example:8082" {
		t.Errorf("buildAIResources() MCP cluster = %v/%q, want the tools backend authority", mcpCluster.GetType(), mcpEndpoint.Hostname)
	}

	if config.NetworkBackends[0].Endpoints[0] != before {
		t.Error("buildAIResources() modified source endpoint")
	}
}

func TestBuildAIResourcesRejectsAndRevokes(t *testing.T) {
	config := aiFixture(t)
	if _, err := buildAIResources(config, "/run/ingate/ingress.sock", ""); err == nil {
		t.Error("buildAIResources(missing egress socket) error = nil, want rejection")
	}

	config.Listeners[0].Hosts[0].ModelRoutes[0].Targets = []aidataplane.ModelRouteTarget{}
	config.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0] = aidataplane.MCPRouteTarget{}

	resources, err := buildAIResources(config, "/run/ingate/ingress.sock", "")
	if err != nil || len(resources.listeners) != 0 || len(resources.clusters) != 1 {
		t.Errorf("buildAIResources(no usable target) = (%+v, %v), want AI Proxy ingress retained without an outlet", resources, err)
	}

	config = aiFixture(t)
	config.NetworkBackends[0].Endpoints[0].Address = "192.0.2.7"

	resources, err = buildAIResources(config, "/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	if err != nil {
		t.Fatalf("buildAIResources(IP endpoint) error = %v", err)
	}

	if len(resources.endpoints) != 1 || resources.endpoints[0].Endpoints[0].LbEndpoints[0].GetEndpoint().Hostname != "192.0.2.7:8081" {
		t.Errorf("buildAIResources(IP endpoint) assignments = %v, want EDS and explicit authority", resources.endpoints)
	}
}

func TestPublishAIAndHTTPPreserveEachOther(t *testing.T) {
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	ai := aiFixture(t)
	httpConfig := dataplane.Config{Backends: []dataplane.Backend{{Name: "ordinary", Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 80, Weight: 1}}}}}
	var workers sync.WaitGroup
	workers.Go(func() {
		if err := publisher.Publish(t.Context(), httpConfig); err != nil {
			t.Errorf("Publish(HTTP) error = %v", err)
		}
	})
	workers.Go(func() {
		if err := publisher.PublishAI(t.Context(), ai); err != nil {
			t.Errorf("PublishAI(model) error = %v", err)
		}
	})
	workers.Wait()

	combined, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(combined) error = %v", err)
	}

	if len(combined.GetResources(resourcev3.ClusterType)) != 4 || len(combined.GetResources(resourcev3.ListenerType)) != 1 {
		t.Fatalf("combined snapshot lost HTTP or AI: clusters=%v listeners=%v", combined.GetResources(resourcev3.ClusterType), combined.GetResources(resourcev3.ListenerType))
	}

	oldRoutes := combined.GetResources(resourcev3.RouteType)[aiEgressName].(*routev3.RouteConfiguration)
	oldRoutesCopy := proto.Clone(oldRoutes)
	oldTarget := oldRoutes.VirtualHosts[0].Routes[0].Name
	ai.NetworkBackends[0].Endpoints[0].Address = "192.0.2.8"
	if err := publisher.PublishAI(t.Context(), ai); err != nil {
		t.Fatalf("PublishAI(changed target) error = %v", err)
	}

	if err := publisher.Publish(t.Context(), httpConfig); err != nil {
		t.Fatalf("Publish(repeated HTTP) error = %v", err)
	}

	changed, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(changed target) error = %v", err)
	}

	newRoutes := changed.GetResources(resourcev3.RouteType)[aiEgressName].(*routev3.RouteConfiguration)
	newTarget := newRoutes.VirtualHosts[0].Routes[0]
	if matched := newTarget.Match.Headers[0].GetStringMatch().GetExact(); matched != oldTarget || matched != newTarget.Name {
		t.Errorf("PublishAI(changed endpoint) matched target = %q, want stable target %q", matched, newTarget.Name)
	}

	if newRoutes != oldRoutes || changed.GetResources(resourcev3.EndpointType)[clusterName(ai.NetworkBackends[0].Name)] == nil {
		t.Errorf("PublishAI(changed endpoint) rebuilt the egress route or omitted the new EDS assignment")
	}

	if !proto.Equal(oldRoutesCopy, combined.GetResources(resourcev3.RouteType)[aiEgressName]) {
		t.Error("PublishAI(changed target) mutated the previous snapshot")
	}

	invalid := ai
	invalid.NetworkBackends = nil
	if err := publisher.PublishAI(t.Context(), invalid); err == nil {
		t.Fatal("PublishAI(invalid) error = nil, want rejection")
	}

	afterInvalid, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil || afterInvalid != changed {
		t.Fatalf("GetSnapshot(after invalid) = (%v, %v), want previous snapshot", afterInvalid, err)
	}

	empty := aidataplane.Config{FormatVersion: aidataplane.FormatVersionV1, Listeners: []aidataplane.Listener{}, Backends: []aidataplane.Backend{}, NetworkBackends: []aidataplane.NetworkBackend{}}
	if err := publisher.PublishAI(t.Context(), empty); err != nil {
		t.Fatalf("PublishAI(revoke) error = %v", err)
	}

	revoked, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(revoked) error = %v", err)
	}

	if len(revoked.GetResources(resourcev3.ClusterType)) != 1 || revoked.GetResources(resourcev3.ClusterType)[clusterName("ordinary")] == nil || len(revoked.GetResources(resourcev3.ListenerType)) != 0 {
		t.Error("PublishAI(revoke) did not remove only AI resources")
	}
}

func TestPublishRetriesWatchAfterCacheInstallation(t *testing.T) {
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	if err := publisher.Publish(t.Context(), dataplane.Config{}); err != nil {
		t.Fatalf("Publish(initial empty) error = %v", err)
	}

	initial, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(initial empty) error = %v", err)
	}

	// 同版本、无已知资源的原生 Watch 先挂起；不接收响应，确保取消产生通知错误。
	responses := make(chan cachev3.Response)
	cancelWatch, err := publisher.cache.CreateWatch(&cachev3.Request{
		Node:        &corev3.Node{Cluster: sharedDataPlaneCluster},
		TypeUrl:     resourcev3.ClusterType,
		VersionInfo: initial.GetVersion(resourcev3.ClusterType),
	}, streamv3.NewSotwSubscription(nil, true), responses)
	if err != nil || cancelWatch == nil {
		t.Fatalf("CreateWatch(current version) error/cancel = %v/%t, want pending watch", err, cancelWatch != nil)
	}

	t.Cleanup(cancelWatch)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err = publisher.PublishAI(ctx, aiFixture(t))

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PublishAI(cancelled notification) error = %v, want context.Canceled", err)
	}

	installed, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil || len(installed.GetResources(resourcev3.ClusterType)) != 3 {
		t.Fatalf("SetSnapshot notification failure did not retain installed AI: snapshot=%v, error=%v", installed, err)
	}

	// 重试 HTTP 时必须保留已安装的 AI，并且相同版本也要恢复尚未完成的 Watch。
	retryCtx, retryCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer retryCancel()
	result := make(chan error, 1)
	var worker sync.WaitGroup
	worker.Go(func() { result <- publisher.Publish(retryCtx, dataplane.Config{}) })
	t.Cleanup(worker.Wait)

	select {
	case response := <-responses:
		if len(response.GetReturnedResources()) != 3 {
			t.Errorf("retry Watch resources = %v, want the installed AI ingress, model and MCP clusters", response.GetReturnedResources())
		}
	case <-retryCtx.Done():
		t.Fatal("Publish(retry unchanged snapshot) did not resume the pending native Watch")
	}

	if err := <-result; err != nil {
		t.Errorf("Publish(retry notification) error = %v, want success", err)
	}

	// 同一份 AI 重试也须保留转换对象，不能依赖 Snapshot 的内容去重掩盖重新构建。
	if err := publisher.PublishAI(t.Context(), aiFixture(t)); err != nil {
		t.Fatalf("PublishAI(retry identical configuration) error = %v", err)
	}

	current, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil || current != installed {
		t.Errorf("PublishAI(notification retry) snapshot = %p, %v, want original %p", current, err, installed)
	}
}

func TestPublishBackendBeforeInitialTopologyDoesNotInstallEmptySnapshot(t *testing.T) {
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	backend := dataplane.Backend{
		Name:      "team-a/orders",
		Endpoints: []dataplane.Endpoint{{Address: "192.0.2.10", Port: 8080, Weight: 1}},
	}
	if err := publisher.PublishBackend(t.Context(), backend); err != nil {
		t.Fatalf("PublishBackend(before initial topology) error = %v, want nil", err)
	}

	if err := publisher.CheckReady(); err == nil {
		t.Error("CheckReady() after PublishBackend without initial topology = nil, want not ready")
	}

	if _, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster); err == nil {
		t.Error("cache.GetSnapshot() after PublishBackend without initial topology = nil, want empty cache")
	}

	if httpErr, aiErr := publisher.PublishTopology(t.Context(), dataplane.Config{Backends: []dataplane.Backend{backend}}, aiFixture(t)); httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology() = (%v, %v), want nil", httpErr, aiErr)
	}

	if err := publisher.CheckReady(); err != nil {
		t.Errorf("CheckReady() after PublishTopology = %v, want nil", err)
	}
}

func TestPublishTopologyReturnsBothErrorsOnNotificationFailure(t *testing.T) {
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	if err := publisher.Publish(t.Context(), dataplane.Config{}); err != nil {
		t.Fatalf("Publish(initial empty) error = %v", err)
	}

	initial, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(initial empty) error = %v", err)
	}

	responses := make(chan cachev3.Response)
	cancelWatch, err := publisher.cache.CreateWatch(&cachev3.Request{
		Node:        &corev3.Node{Cluster: sharedDataPlaneCluster},
		TypeUrl:     resourcev3.ClusterType,
		VersionInfo: initial.GetVersion(resourcev3.ClusterType),
	}, streamv3.NewSotwSubscription(nil, true), responses)
	if err != nil || cancelWatch == nil {
		t.Fatalf("CreateWatch() error/cancel = %v/%t, want pending watch", err, cancelWatch != nil)
	}

	t.Cleanup(cancelWatch)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	httpConfig := dataplane.Config{
		Backends: []dataplane.Backend{{
			Name:      "team-a/orders",
			Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 80, Weight: 1}},
		}},
	}
	httpErr, aiErr := publisher.PublishTopology(ctx, httpConfig, aiFixture(t))

	if !errors.Is(httpErr, context.Canceled) || !errors.Is(aiErr, context.Canceled) {
		t.Errorf("PublishTopology(canceled notification) = (%v, %v), want both context.Canceled", httpErr, aiErr)
	}
}

func aiFixture(t *testing.T) aidataplane.Config {
	t.Helper()
	data, err := os.ReadFile("../../../pkg/aidataplane/testdata/v1.json")
	if err != nil {
		t.Fatalf("ReadFile(AI golden) error = %v", err)
	}

	var config aidataplane.Config
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("Unmarshal(AI golden) error = %v", err)
	}

	if err := aidataplane.Validate(config); err != nil {
		t.Fatalf("Validate(AI golden) error = %v", err)
	}

	return config
}

// buildAIResources 让既有资源契约测试覆盖生产转换的首次构建，而非只验证参考实现。
func buildAIResources(config aidataplane.Config, ingressSocket, egressSocket string) (resourceSet, error) {
	publisher := NewPublisher(ingressSocket, egressSocket)
	if err := publisher.PublishAI(context.Background(), config); err != nil {
		return resourceSet{}, err
	}

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		return resourceSet{}, err
	}

	if err := validateSnapshot(snapshot.(*cachev3.Snapshot)); err != nil {
		return resourceSet{}, err
	}

	result := resourceSet{}
	for _, item := range snapshot.GetResources(resourcev3.ListenerType) {
		result.listeners = append(result.listeners, item.(*listenerv3.Listener))
	}

	for _, item := range snapshot.GetResources(resourcev3.RouteType) {
		result.routes = append(result.routes, item.(*routev3.RouteConfiguration))
	}

	clusters := snapshot.GetResources(resourcev3.ClusterType)
	for _, name := range []string{aiIngressCluster} {
		if item := clusters[name]; item != nil {
			result.clusters = append(result.clusters, item.(*clusterv3.Cluster))
		}
	}

	for _, network := range config.NetworkBackends {
		if item := clusters[clusterName(network.Name)]; item != nil {
			result.clusters = append(result.clusters, item.(*clusterv3.Cluster))
		}
	}

	for _, item := range snapshot.GetResources(resourcev3.EndpointType) {
		result.endpoints = append(result.endpoints, item.(*endpointv3.ClusterLoadAssignment))
	}

	return result, nil
}

func TestBuildAIResourcesRegistersEveryMCPExitWithOneIngressRoute(t *testing.T) {
	config := aiFixture(t)
	host := &config.Listeners[0].Hosts[0]
	host.ModelRoutes = []aidataplane.ModelRoute{}
	config.Backends = []aidataplane.Backend{}
	host.MCPRoutes[0].Targets = append(host.MCPRoutes[0].Targets,
		aidataplane.MCPRouteTarget{BackendName: config.NetworkBackends[0].Name, BackendPath: "/other"},
		aidataplane.MCPRouteTarget{},
	)

	resources, err := buildAIResources(config, "/run/ingate/ingress.sock", "/run/ingate/egress.sock")
	if err != nil {
		t.Fatalf("buildAIResources(aggregate): %v", err)
	}

	entry := ingressForHost(*host)
	if !slices.Equal(entry.mcp, []string{"/mcp"}) {
		t.Fatalf("aggregated MCP ingress = %v, want a single exact /mcp route", entry)
	}

	egress := resources.routes[0].VirtualHosts[0].Routes
	if len(resources.clusters) != 3 || len(egress) != 3 || egress[2].GetDirectResponse().GetStatus() != 503 {
		t.Fatalf("aggregated MCP clusters/routes = %d/%d, want ingress, two distinct exit clusters and 503 fallback", len(resources.clusters), len(egress))
	}

	for _, network := range config.NetworkBackends {
		target, err := aidataplane.MCPTargetName(network)
		if err != nil {
			t.Fatalf("MCPTargetName(%s): %v", network.Name, err)
		}

		found := false
		for _, route := range egress[:2] {
			if route.GetMatch().GetHeaders()[0].GetStringMatch().GetExact() == target && route.GetRoute().GetCluster() == clusterName(network.Name) {
				found = true
			}
		}

		if !found {
			t.Errorf("MCP network %s is missing exit target %s", network.Name, target)
		}
	}
}
