package envoy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	streamv3 "github.com/envoyproxy/go-control-plane/pkg/server/stream/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
)

func TestPublishReplacesCompleteConfiguration(t *testing.T) {
	publisher := NewPublisher("", "")
	config := dataplane.Config{
		Listeners: []dataplane.Listener{{
			Port: 8080,
			Hosts: []dataplane.Host{{
				Name:     "gateway/main/listener/http",
				Hostname: "example.com",
				Routes: []dataplane.Route{{
					Name:        "api",
					PathType:    dataplane.PathMatchPrefix,
					Path:        "/api",
					BackendName: "backend",
				}},
			}},
		}},
		Backends: []dataplane.Backend{{
			Name:      "backend",
			Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 9000, Weight: 1}},
		}},
	}

	if err := publisher.Publish(context.Background(), config); err != nil {
		t.Fatalf("Publish(config) error = %v, want nil", err)
	}

	first, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after config) error = %v, want nil", err)
	}

	for _, typeURL := range []resourcev3.Type{
		resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
	} {
		if got, want := len(first.GetResources(typeURL)), 1; got != want {
			t.Errorf("Publish(config) %s resources = %d, want %d", typeURL, got, want)
		}
	}

	if err := publisher.Publish(context.Background(), config); err != nil {
		t.Fatalf("Publish(config) repeated error = %v, want nil", err)
	}

	again, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after repeated publish) error = %v, want nil", err)
	}

	if again != first {
		t.Error("Publish(config) repeated replaced an unchanged snapshot")
	}

	config.Listeners[0].Hosts[0].Routes[0].PathType = "Unknown"
	if err := publisher.Publish(context.Background(), config); err == nil {
		t.Error("Publish(invalid route) error = nil, want build error")
	}

	afterInvalid, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after invalid publish) error = %v, want nil", err)
	}

	if afterInvalid != first {
		t.Error("Publish(invalid route) replaced the last valid snapshot")
	}

	config.Listeners[0].Hosts[0].Routes[0].PathType = dataplane.PathMatchPrefix
	config.Backends[0].Endpoints[0].Address = "192.0.2.2"
	if err := publisher.Publish(context.Background(), config); err != nil {
		t.Fatalf("Publish(changed endpoint) error = %v, want nil", err)
	}

	changed, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after endpoint change) error = %v, want nil", err)
	}

	if got, want := changed.GetVersion(resourcev3.EndpointType), first.GetVersion(resourcev3.EndpointType); got == want {
		t.Errorf("Publish(changed endpoint) EDS version = %q, want different from %q", got, want)
	}

	for _, typeURL := range []resourcev3.Type{resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType} {
		if got, want := changed.GetVersion(typeURL), first.GetVersion(typeURL); got != want {
			t.Errorf("Publish(changed endpoint) %s version = %q, want %q", typeURL, got, want)
		}
	}

	if err := publisher.Publish(context.Background(), dataplane.Config{}); err != nil {
		t.Fatalf("Publish(empty) error = %v, want nil", err)
	}

	empty, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after empty publish) error = %v, want nil", err)
	}

	for _, typeURL := range []resourcev3.Type{
		resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
	} {
		if got := len(empty.GetResources(typeURL)); got != 0 {
			t.Errorf("Publish(empty) %s resources = %d, want 0", typeURL, got)
		}
	}
}

func TestPublishDirectResponseAndRecovery(t *testing.T) {
	publisher := NewPublisher("", "")
	config := dataplane.Config{
		Listeners: []dataplane.Listener{{
			Port: 8080,
			Hosts: []dataplane.Host{{
				Name: "edge/http",
				Routes: []dataplane.Route{{
					Name:     "missing",
					PathType: dataplane.PathMatchPrefix,
					Path:     "/api",
				}},
			}},
		}},
	}
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatalf("Publish(direct response): %v", err)
	}

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	routes := snapshot.GetResources(resourcev3.RouteType)["route/8080"].(*routev3.RouteConfiguration)
	if got := routes.VirtualHosts[0].Routes[0].GetDirectResponse().GetStatus(); got != 500 {
		t.Errorf("direct response status = %d, want 500", got)
	}

	config.Listeners[0].Hosts[0].Routes[0].BackendName = "backend"
	config.Backends = []dataplane.Backend{{
		Name:      "backend",
		Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 9000, Weight: 1}},
	}}
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatalf("Publish(recovered backend): %v", err)
	}

	snapshot, err = publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	routes = snapshot.GetResources(resourcev3.RouteType)["route/8080"].(*routev3.RouteConfiguration)
	if got := routes.VirtualHosts[0].Routes[0].GetRoute().GetCluster(); got != "backend/backend" {
		t.Errorf("recovered route cluster = %q, want backend/backend", got)
	}
}

func TestNewSnapshotRejectsMissingCluster(t *testing.T) {
	_, err := newSnapshot(resourceSet{routes: []*routev3.RouteConfiguration{{
		Name: "route/8080",
		VirtualHosts: []*routev3.VirtualHost{{
			Name: "host", Domains: []string{"example.com"},
			Routes: []*routev3.Route{{
				Name: "api",
				Action: &routev3.Route_Route{Route: &routev3.RouteAction{
					ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: "backend/missing"},
				}},
			}},
		}},
	}}})
	if err == nil {
		t.Error("newSnapshot(route without cluster) error = nil, want reference error")
	}
}

func TestDeltaNotificationFailureRetainsDesiredAndRetries(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "")
	initial := publishTestSnapshot(t, publisher, config)
	responses := make(chan cachev3.DeltaResponse)
	subscription := streamv3.NewDeltaSubscription([]string{"*"}, nil, initial.GetVersionMap(resourcev3.EndpointType), true)
	cancelWatch, err := publisher.cache.CreateDeltaWatch(&cachev3.DeltaRequest{
		Node:          &corev3.Node{Cluster: sharedDataPlaneCluster},
		TypeUrl:       resourcev3.EndpointType,
		ResponseNonce: "accepted",
	}, subscription, responses)
	if err != nil || cancelWatch == nil {
		t.Fatalf("CreateDeltaWatch(current EDS) error/cancel = %v/%t, want pending watch", err, cancelWatch != nil)
	}

	t.Cleanup(cancelWatch)
	config.Backends[0].Endpoints[0].Address = "192.0.2.3"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err = publisher.Publish(ctx, config)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Publish(cancelled Delta notification) error = %v, want context.Canceled", err)
	}

	desired := getTestResource(t, publisher, resourcev3.EndpointType, "backend/orders").(*endpointv3.ClusterLoadAssignment)
	address := desired.Endpoints[0].LbEndpoints[0].GetEndpoint().GetAddress().GetSocketAddress().GetAddress()
	if address != "192.0.2.3" {
		t.Fatalf("published endpoint after canceled notification = %q, want 192.0.2.3", address)
	}

	retryCtx, retryCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer retryCancel()
	result := make(chan error, 1)
	var worker sync.WaitGroup
	worker.Go(func() { result <- publisher.Publish(retryCtx, config) })
	t.Cleanup(worker.Wait)

	select {
	case response := <-responses:
		message, err := response.GetDeltaDiscoveryResponse()
		if err != nil {
			t.Fatalf("GetDeltaDiscoveryResponse(retry) error = %v", err)
		}

		if len(message.Resources) != 1 || message.Resources[0].Name != "backend/orders" || len(message.RemovedResources) != 0 {
			t.Errorf("Delta notification retry = %v, want only changed backend/orders", message)
		}
	case <-retryCtx.Done():
		t.Fatal("Publish(identical retry) did not resume the pending Delta Watch")
	}

	if err := <-result; err != nil {
		t.Fatalf("Publish(Delta retry) error = %v", err)
	}

	if getTestResource(t, publisher, resourcev3.EndpointType, "backend/orders") != desired {
		t.Error("Publish(Delta retry) rebuilt the unchanged endpoint assignment")
	}
}
