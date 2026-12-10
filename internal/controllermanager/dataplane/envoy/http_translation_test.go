package envoy

import (
	"testing"

	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestPublishRetainsTranslationAfterRejectedCandidate(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "")
	first := publishTestSnapshot(t, publisher, config)
	previousRoute := getTestResource(t, publisher, resourcev3.RouteType, "route/8080")
	previousBackend := getTestResource(t, publisher, resourcev3.ClusterType, "backend/operations")

	// 同批修改两份 RDS，其中一份无法转换时应保留旧快照。
	config.Listeners[0].Hosts[0].Routes[0].Path = "/changed"
	config.Listeners[1].Hosts[0].Routes[0].PathType = "Unknown"

	if err := publisher.Publish(t.Context(), config); err == nil {
		t.Fatal("Publish(invalid route) error = nil, want candidate rejected")
	}

	if getTestResource(t, publisher, resourcev3.RouteType, "route/8080") != previousRoute || getTestResource(t, publisher, resourcev3.ClusterType, "backend/operations") != previousBackend {
		t.Error("failed conversion partially replaced HTTP translation cache")
	}

	emptyAI := aidataplane.Config{
		FormatVersion:   aidataplane.FormatVersionV1,
		Listeners:       []aidataplane.Listener{},
		Backends:        []aidataplane.Backend{},
		NetworkBackends: []aidataplane.NetworkBackend{},
	}

	if err := publisher.PublishAI(t.Context(), emptyAI); err != nil {
		t.Fatalf("PublishAI(after rejected HTTP) error = %v, want original HTTP state usable", err)
	}

	current, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after rejected candidates) error = %v", err)
	}

	if current != first {
		t.Error("rejected candidates changed the previous valid snapshot")
	}
}
