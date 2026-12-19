package server

import (
	"context"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func TestAuthorizeDeltaRequestEnforcesMTLSAndRoleBoundaries(t *testing.T) {
	t.Parallel()

	// 未启用 mTLS 时，默认同时拒绝 SecretType 与包含上游密钥的 AIResourceType。
	if err := authorizeDeltaRequest(nil, false, nil, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.SecretType}); err == nil {
		t.Fatal("SecretType without mTLS must be denied")
	}

	if err := authorizeDeltaRequest(nil, false, nil, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: gateway.AIResourceType}); err == nil {
		t.Fatal("AIResourceType without mTLS must be denied unless allowInsecureAI is explicitly set")
	}

	if err := authorizeDeltaRequest(nil, true, nil, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: gateway.AIResourceType}); err != nil {
		t.Fatalf("AIResourceType with explicit allowInsecureAI should be allowed in dev mode, got %v", err)
	}

	sec := &Security{}
	edgeRoles := map[string]bool{RoleEdge: true}
	if err := authorizeDeltaRequest(sec, false, edgeRoles, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: gateway.EdgeResourceType}); err != nil {
		t.Fatalf("edge should be allowed to subscribe to EdgeResourceType, got %v", err)
	}

	if err := authorizeDeltaRequest(sec, false, edgeRoles, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: gateway.AIResourceType}); err == nil {
		t.Fatal("edge must be denied from subscribing to AIResourceType")
	}
}

func TestPublisherPartitionsAIAndEdgeCachesPerInstanceGroup(t *testing.T) {
	t.Parallel()

	pub := NewPublisher(compiler.Options{})
	ctx := context.Background()

	defaultSnap := resource.Snapshot{
		Cluster:         gateway.DefaultCluster,
		Revision:        10,
		BlockedAccounts: []resource.BlockedAccount{{Namespace: "default", Principal: "default-blocked"}},
	}
	canarySnap := resource.Snapshot{
		Cluster:         gateway.DefaultCluster,
		Revision:        11,
		BlockedAccounts: []resource.BlockedAccount{{Namespace: "default", Principal: "canary-blocked"}},
	}

	if _, err := pub.PublishForGroup(ctx, "default", defaultSnap); err != nil {
		t.Fatalf("PublishForGroup(default) error = %v", err)
	}

	if _, err := pub.PublishForGroup(ctx, "canary", canarySnap); err != nil {
		t.Fatalf("PublishForGroup(canary) error = %v", err)
	}

	if pub.GroupRevision("default") != 10 || pub.GroupRevision("canary") != 11 {
		t.Fatalf("group revisions = (default:%d, canary:%d), want (10, 11)", pub.GroupRevision("default"), pub.GroupRevision("canary"))
	}

	defaultRes := pub.ensureGroupLinearCaches("default").edge.GetResources()
	canaryRes := pub.ensureGroupLinearCaches("canary").edge.GetResources()

	if _, ok := defaultRes["blocked-account/default/default-blocked"]; !ok {
		t.Error("default edge cache missing default-blocked")
	}

	if _, ok := defaultRes["blocked-account/default/canary-blocked"]; ok {
		t.Error("default edge cache contaminated by canary-blocked")
	}

	if _, ok := canaryRes["blocked-account/default/canary-blocked"]; !ok {
		t.Error("canary edge cache missing canary-blocked")
	}

	if _, ok := canaryRes["blocked-account/default/default-blocked"]; ok {
		t.Error("canary edge cache contaminated by default-blocked")
	}

	canaryMeta, _ := structpb.NewStruct(map[string]any{"instance_group": "canary"})
	if got := extractInstanceGroup(&corev3.Node{Metadata: canaryMeta}); got != "canary" {
		t.Errorf("extractInstanceGroup(canary) = %q, want canary", got)
	}
}

func TestPublisherRollbackToLKG(t *testing.T) {
	t.Parallel()

	pub := NewPublisher(compiler.Options{})
	ctx := context.Background()

	if _, err := pub.Publish(ctx, resource.Snapshot{Cluster: gateway.DefaultCluster, Revision: 1}); err != nil {
		t.Fatalf("Publish(rev=1) error = %v", err)
	}

	if _, err := pub.Publish(ctx, resource.Snapshot{Cluster: gateway.DefaultCluster, Revision: 2}); err != nil {
		t.Fatalf("Publish(rev=2) error = %v", err)
	}

	if pub.LatestRevision() != 2 {
		t.Fatalf("LatestRevision() = %d, want 2", pub.LatestRevision())
	}

	if err := pub.RollbackToLKG(ctx); err != nil {
		t.Fatalf("RollbackToLKG() error = %v", err)
	}

	if pub.LatestRevision() != 1 {
		t.Fatalf("LatestRevision() after rollback = %d, want 1", pub.LatestRevision())
	}
}

func TestControlServiceEdgeCountDebounceAndFlush(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()

		return now
	}

	var flushed []NodeHeartbeat
	svc := NewControlService(ControlServiceOptions{
		ScaleDownDebounce: 30 * time.Second,
		StatusFlushPeriod: time.Hour,
		NodeTTL:           60 * time.Second,
		Now:               clock,
		Flusher: func(_ context.Context, nodes []NodeHeartbeat) error {
			mu.Lock()
			flushed = append([]NodeHeartbeat(nil), nodes...)
			mu.Unlock()

			return nil
		},
	})

	if n := svc.recordHeartbeat("default/edge-1", NodeHeartbeat{Cluster: "default", NodeID: "edge-1", Role: "edge", LastSeen: now}); n != 1 {
		t.Fatalf("edge count after 1 node = %d, want 1", n)
	}

	if n := svc.recordHeartbeat("default/edge-2", NodeHeartbeat{Cluster: "default", NodeID: "edge-2", Role: "edge", LastSeen: now}); n != 2 {
		t.Fatalf("edge count after 2 nodes = %d, want 2", n)
	}

	svc.removeNode("default/edge-2")
	mu.Lock()
	now = now.Add(10 * time.Second)
	mu.Unlock()
	if got := svc.ActiveEdgeCount(); got != 2 {
		t.Fatalf("edge count during debounce = %d, want 2", got)
	}

	mu.Lock()
	now = now.Add(25 * time.Second)
	mu.Unlock()
	if got := svc.ActiveEdgeCount(); got != 1 {
		t.Fatalf("edge count after debounce = %d, want 1", got)
	}

	svc.flushOnce(context.Background())
	mu.Lock()
	flushedCount := len(flushed)
	mu.Unlock()
	if flushedCount != 1 {
		t.Fatalf("flushed node count = %d, want 1", flushedCount)
	}
}
