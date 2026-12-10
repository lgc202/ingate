package envoy

import (
	"slices"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	earlymutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestAccessLogEnabledOnlyOnPublicListener(t *testing.T) {
	const socket = "/run/ingate/als.sock"
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", WithAccessLogSocket(socket))
	ai := aiFixture(t)
	host := ai.Listeners[0].Hosts[0]
	config := dataplane.Config{Listeners: []dataplane.Listener{{
		Port: 8080, Hosts: []dataplane.Host{{Name: host.Name, Hostname: "gateway.example.com"}},
	}}}

	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	if err := publisher.PublishAI(t.Context(), ai); err != nil {
		t.Fatal(err)
	}

	public := getTestResource(t, publisher, resourcev3.ListenerType, "listener/8080").(*listenerv3.Listener)
	internal := getTestResource(t, publisher, resourcev3.ListenerType, aiEgressName).(*listenerv3.Listener)
	publicHCM, internalHCM := new(hcmv3.HttpConnectionManager), new(hcmv3.HttpConnectionManager)
	if err := public.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(publicHCM); err != nil {
		t.Fatal(err)
	}

	if err := internal.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(internalHCM); err != nil {
		t.Fatal(err)
	}

	if len(publicHCM.AccessLog) != 1 || !publicHCM.GetAlwaysSetRequestIdInResponse() || len(publicHCM.EarlyHeaderMutationExtensions) != 1 {
		t.Fatalf("public listener did not enable ALS and canonical request IDs: %v", publicHCM)
	}

	mutation := new(earlymutationv3.HeaderMutation)
	if err := publicHCM.EarlyHeaderMutationExtensions[0].GetTypedConfig().UnmarshalTo(mutation); err != nil {
		t.Fatal(err)
	}

	if len(mutation.Mutations) != 1 || mutation.Mutations[0].GetRemove() != "x-request-id" || !publicHCM.GetGenerateRequestId().GetValue() {
		t.Errorf("public listener must remove caller request ID and enable generation: %v", publicHCM)
	}

	if len(internalHCM.AccessLog) != 0 {
		t.Error("internal egress would report a second Envoy access log")
	}

	routes := getTestResource(t, publisher, resourcev3.RouteType, "route/8080").(*routev3.RouteConfiguration).VirtualHosts[0].Routes
	hasStartTime := func(headers []*corev3.HeaderValueOption) bool {
		return slices.ContainsFunc(headers, func(header *corev3.HeaderValueOption) bool {
			return header.GetHeader().GetKey() == accesslog.StartTimeHeader &&
				header.GetHeader().GetValue() == "%START_TIME%" &&
				header.GetAppendAction() == corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD
		})
	}
	for _, route := range routes[:2] {
		if !hasStartTime(route.GetRequestHeadersToAdd()) {
			t.Errorf("model route %q does not replace the client-supplied log time", route.GetName())
		}
	}

	if hasStartTime(routes[2].GetRequestHeadersToAdd()) {
		t.Errorf("model list route %q should not inject access log start time", routes[2].GetName())
	}

	if len(routes) <= 3 {
		t.Fatal("expected at least one MCP route in AI fixture")
	}

	for _, route := range routes[3:] {
		if !hasStartTime(route.GetRequestHeadersToAdd()) {
			t.Errorf("MCP route %q does not replace the client-supplied log time", route.GetName())
		}
	}

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	if snapshot.GetResources(resourcev3.ClusterType)[accessLogCluster] == nil {
		t.Error("public listener has no ALS destination cluster")
	}
}
