package xds

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func TestResourceBatchUpdatesOnlyAffectedEntry(t *testing.T) {
	client := NewClient(nil, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	entry, rule := testResources()
	otherEntry, otherRule := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	otherRule.Name, otherRule.GetModelRule().EntryRefs[0].HostName = "other-rule", "other-host"
	applyTestBatch(t, client, entry, rule, otherEntry, otherRule)
	previous, _ := client.Snapshot()
	hostEntry := aidataplane.Entry{Port: 8080, HostName: "host"}
	otherHostEntry := aidataplane.Entry{Port: 8080, HostName: "other-host"}
	before, err := previous.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now())
	if err != nil {
		t.Fatalf("ResolveModel(initial) error = %v", err)
	}

	// 更新一个规则，不影响另一个入口；已捕获快照继续交付旧目标。
	rule.GetModelRule().GetTargets().GetTargets()[0].ModelNameOverride = "code-v3"
	batch := testBatch(t, rule)
	batch.Resources[0].Version = client.versions[rule.Name]
	batch.Resources[0].Aliases = []string{"model-rule"}
	if err := client.apply(batch); err != nil {
		t.Fatalf("apply(rule update with reused version and aliases): %v", err)
	}

	current, _ := client.Snapshot()
	after, err := current.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || len(after.Targets) != 1 || after.Targets[0].ModelNameOverride != "code-v3" {
		t.Fatalf("ResolveModel(updated) = (%+v, %v), want code-v3", after, err)
	}

	if otherAfter, err := current.ResolveModel(otherHostEntry, "coding", ConsumerCredentials{}, time.Now()); err != nil || len(otherAfter.Targets) != 1 || otherAfter.Targets[0].ModelNameOverride != "code-v2" {
		t.Errorf("unrelated entry changed after rule update: (%+v, %v)", otherAfter, err)
	}

	stillBefore, err := previous.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || !slices.Equal(stillBefore.Targets, before.Targets) {
		t.Errorf("ResolveModel(captured view) = (%+v, %v), want unchanged %+v", stillBefore, err, before)
	}

	// 调用方修改 protobuf 不得影响已经解码、应用的快照。
	rule.GetModelRule().GetTargets().GetTargets()[0].ModelNameOverride = "caller mutation"
	got, err := current.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || !slices.Equal(got.Targets, after.Targets) {
		t.Errorf("ResolveModel(after source mutation) = (%+v, %v), want %+v", got, err, after)
	}

	unchanged := proto.CloneOf(rule)
	unchanged.GetModelRule().GetTargets().GetTargets()[0].ModelNameOverride = "code-v3"
	applyTestBatch(t, client, unchanged)
	if got, _ := client.Snapshot(); got != current {
		t.Error("apply(identical contents) replaced the active snapshot")
	}
}

func TestResourceBatchRejectsInvalidWithoutChangingAcceptedState(t *testing.T) {
	entry, rule := testResources()
	for _, tt := range []struct {
		name   string
		change func(*discoveryv3.DeltaDiscoveryResponse)
	}{
		{name: "wrong type", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.TypeUrl = "unknown" }},
		{name: "missing nonce", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Nonce = "" }},
		{name: "missing version", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Resources[0].Version = "" }},
		{name: "missing payload", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Resources[0].Resource = nil }},
		{name: "name mismatch", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Resources[0].Name = "other" }},
		{name: "duplicate update", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Resources = append(r.Resources, r.Resources[0]) }},
		{name: "update and removal", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.RemovedResources = []string{rule.Name} }},
		{name: "duplicate removal", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.RemovedResources = []string{"unknown", "unknown"} }},
		{name: "missing entry", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.RemovedResources = []string{entry.Name} }},
		{name: "invalid protobuf", change: func(r *discoveryv3.DeltaDiscoveryResponse) { r.Resources[0].Resource.Value = []byte{255} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(nil, "test", slog.Default())
			applyTestBatch(t, client, entry, rule)
			previous, _ := client.Snapshot()
			versions := maps.Clone(client.versions)
			response := testBatch(t, rule)
			tt.change(response)

			err := client.apply(response)
			if err == nil {
				t.Fatal("apply(invalid batch) error = nil, want rejection")
			}

			current, _ := client.Snapshot()
			if current != previous || !maps.Equal(versions, client.versions) {
				t.Error("apply(rejected batch) changed the active snapshot or accepted versions")
			}
		})
	}
}

func TestResourceBatchRebindsAndDeletesTogether(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	applyTestBatch(t, client, entry, rule)
	entry.Name, entry.GetEntry().HostName = "new-entry", "new-host"
	rule.GetModelRule().EntryRefs[0].HostName = "new-host"
	response := testBatch(t, entry, rule)
	response.RemovedResources = []string{"entry"}

	if err := client.apply(response); err != nil {
		t.Fatalf("apply(rebind and delete old entry) error = %v", err)
	}

	view, _ := client.Snapshot()
	if _, err := view.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); !errors.Is(err, ErrModelRouteNotFound) {
		t.Errorf("ResolveModel(old entry) error = %v, want no route", err)
	}

	if _, err := view.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "new-host"}, "coding", ConsumerCredentials{}, time.Now()); err != nil {
		t.Errorf("ResolveModel(new entry) error = %v", err)
	}

	if err := client.apply(&discoveryv3.DeltaDiscoveryResponse{
		TypeUrl: aidataplane.ResourceType, Nonce: "empty", RemovedResources: []string{"new-entry", "rule"},
	}); err != nil {
		t.Fatalf("apply(remove all) error = %v", err)
	}

	empty, loaded := client.Snapshot()
	if !loaded || len(empty.entries) != 0 || len(client.resources) != 0 {
		t.Errorf("Snapshot(remove all) = (%+v, %t), want valid empty state without stale resources", empty, loaded)
	}
}

func TestResourceModelOrderingAndScope(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, exact := testResources()
	fallback := proto.CloneOf(exact)
	fallback.Name = "fallback"
	fallback.GetModelRule().Origin.Name = "first-by-name"
	fallback.GetModelRule().Matches[0].Condition = &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}
	fallback.GetModelRule().GetTargets().GetTargets()[0].ModelNameOverride = "fallback"
	exact.GetModelRule().Origin.CreationTime = timestamppb.New(time.Unix(20, 0))
	applyTestBatch(t, client, fallback, exact, entry)
	view, _ := client.Snapshot()

	hostEntry := aidataplane.Entry{Port: 8080, HostName: "host"}
	got, err := view.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || len(got.Targets) != 1 || got.Targets[0].ModelNameOverride != "code-v2" {
		t.Errorf("ResolveModel(exact before older catch-all) = (%+v, %v), want code-v2", got, err)
	}

	got, err = view.ResolveModel(hostEntry, "other", ConsumerCredentials{}, time.Now())
	if err != nil || len(got.Targets) != 1 || got.Targets[0].ModelNameOverride != "fallback" {
		t.Errorf("ResolveModel(catch-all) = (%+v, %v), want fallback", got, err)
	}

	for _, key := range []aidataplane.Entry{{Port: 9090, HostName: "host"}, {Port: 8080, HostName: "other"}} {
		if _, err := view.ResolveModel(key, "coding", ConsumerCredentials{}, time.Now()); !errors.Is(err, ErrModelRouteNotFound) {
			t.Errorf("ResolveModel(%+v) error = %v, want no cross-entry fallback", key, err)
		}
	}

	exact.GetModelRule().Outcome = &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}}
	applyTestBatch(t, client, exact)
	view, _ = client.Snapshot()
	if _, err := view.ResolveModel(hostEntry, "coding", ConsumerCredentials{}, time.Now()); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("ResolveModel(unavailable exact) error = %v, want refusal without catch-all fallback", err)
	}
}

func TestResourceMCPOrderingAndNoFallback(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	first := &aidataplanev1.Resource{Name: "first", Payload: &aidataplanev1.Resource_McpRoute{McpRoute: &aidataplanev1.MCPRoute{
		EntryRefs: rule.GetModelRule().EntryRefs, Origin: rule.GetModelRule().Origin, Path: "/mcp",
		Targets: []*aidataplanev1.MCPTarget{{ToolPrefix: "target-0", Resolution: &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}}},
	}}}
	second := proto.CloneOf(first)
	second.Name = "second"
	second.GetMcpRoute().Origin.Name = "z"
	second.GetMcpRoute().Targets[0].Resolution = &aidataplanev1.MCPTarget_Endpoint{Endpoint: &aidataplanev1.MCPTargetEndpoint{NetworkBackendName: "network", BackendPath: "/stream", TargetName: "target"}}
	applyTestBatch(t, client, second, entry, first)
	view, _ := client.Snapshot()

	hostEntry := aidataplane.Entry{Port: 8080, HostName: "host"}
	got, err := view.ResolveMCP(hostEntry, "/mcp", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if target, ok := got.TargetForPrefix("target-0"); !ok || !target.Unavailable {
		t.Errorf("TargetForPrefix(first unavailable) = (%+v, %t), want unavailable without fallback", target, ok)
	}

	if _, err := view.ResolveMCP(hostEntry, "/mcp/", nil, time.Now()); !errors.Is(err, ErrMCPRouteNotFound) {
		t.Errorf("ResolveMCP(trailing slash) error = %v, want exact path mismatch", err)
	}

	response := testBatch(t)
	response.RemovedResources = []string{"first"}
	if err := client.apply(response); err != nil {
		t.Fatal(err)
	}

	view, _ = client.Snapshot()
	got, err = view.ResolveMCP(hostEntry, "/mcp", nil, time.Now())
	if err != nil || got.Targets[0].BackendPath != "/stream" || got.Targets[0].TargetName != "target" {
		t.Errorf("ResolveMCP(after delete winner) = (%+v, %v), want remaining configured target", got, err)
	}
}

func TestSnapshotConcurrentWithResourceUpdates(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	applyTestBatch(t, client, entry, rule)
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for range 100 {
				view, loaded := client.Snapshot()
				if !loaded {
					t.Error("Snapshot(concurrent update) returned no snapshot")
					return
				}

				if _, err := view.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); err != nil {
					t.Errorf("ResolveModel(concurrent update) error = %v", err)
				}
			}
		})
	}

	for i := range 50 {
		rule.GetModelRule().GetTargets().GetTargets()[0].ModelNameOverride = string(rune('a' + i))
		applyTestBatch(t, client, rule)
	}

	readers.Wait()
}

func TestModelCandidateOrderUsesOriginAndPositions(t *testing.T) {
	_, resource := testResources()
	base := resource.GetModelRule().Origin
	older := proto.CloneOf(base)
	older.CreationTime = timestamppb.New(time.Unix(0, 0))
	otherNamespace := proto.CloneOf(base)
	otherNamespace.Namespace = "team-b"
	for _, tt := range []struct{ a, b modelCandidate }{
		{a: modelCandidate{origin: older}, b: modelCandidate{origin: base}},
		{a: modelCandidate{origin: base}, b: modelCandidate{origin: otherNamespace}},
		{a: modelCandidate{origin: base}, b: modelCandidate{origin: base, ruleIndex: 1}},
		{a: modelCandidate{origin: base}, b: modelCandidate{origin: base, matchIndex: 1}},
	} {
		if got := compareModelCandidates(tt.a, tt.b); got >= 0 {
			t.Errorf("compareModelCandidates() = %d, want negative (-want +got):\n%s", got, cmp.Diff(tt.a, tt.b, cmp.AllowUnexported(modelCandidate{})))
		}
	}
}

func TestListModelsUsesEffectiveRoutesAndGrants(t *testing.T) {
	entry, protected := testResources()
	protectedRule := protected.GetModelRule()
	protectedRule.RequireConsumerAuth = true
	protectedRule.Matches = append(protectedRule.Matches, &aidataplanev1.ModelMatch{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "internal"},
	})

	public := proto.CloneOf(protected)
	public.Name = "public-rule"
	publicRule := public.GetModelRule()
	publicRule.Origin.Name = "public-route"
	publicRule.Origin.CreationTime = timestamppb.New(time.Unix(3, 0))
	publicRule.RequireConsumerAuth = false
	for _, model := range []string{"z-public", "a-public", "broken"} {
		publicRule.Matches = append(publicRule.Matches, &aidataplanev1.ModelMatch{
			Condition: &aidataplanev1.ModelMatch_Exact{Exact: model},
		})
	}

	unavailable := proto.CloneOf(public)
	unavailable.Name = "unavailable-rule"
	unavailableRule := unavailable.GetModelRule()
	unavailableRule.Origin.Name = "unavailable-route"
	unavailableRule.Origin.CreationTime = timestamppb.New(time.Unix(2, 0))
	unavailableRule.Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "broken"},
	}}
	unavailableRule.Outcome = &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}}

	wildcard := proto.CloneOf(public)
	wildcard.Name = "wildcard-rule"
	wildcardRule := wildcard.GetModelRule()
	wildcardRule.Origin.Name = "wildcard-route"
	wildcardRule.Origin.CreationTime = timestamppb.New(time.Unix(0, 0))
	wildcardRule.Matches = []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}}
	wildcardRule.EntryRefs = append(wildcardRule.EntryRefs, &aidataplanev1.EntryReference{Port: 8080, HostName: "wildcard"})

	now := time.Unix(1000, 0)
	client := NewClient(nil, "test", slog.Default())
	applyTestBatch(t, client,
		entry, protected, public, unavailable, wildcard,
		&aidataplanev1.Resource{Name: "wildcard-entry", Payload: &aidataplanev1.Resource_Entry{
			Entry: &aidataplanev1.Entry{Port: 8080, HostName: "wildcard"},
		}},
		testConsumerKey("team-a", "allowed", "allowed-key", "client-a", now.Add(time.Hour)),
		testConsumerKey("team-a", "without-grant", "no-grant-key", "client-b", time.Time{}),
		testConsumerKey("team-b", "other", "other-key", "client-a", time.Time{}),
		testConsumerKey("team-a", "expired", "expired-key", "client-a", now),
		testModelAuthorization("team-a", "coding", "client-a", "coding"),
	)
	config, _ := client.Snapshot()

	publicModels := []Model{{ID: "a-public", CreatedAt: 3}, {ID: "z-public", CreatedAt: 3}}
	for _, tt := range []struct {
		name          string
		host          string
		authorization []string
		want          []Model
		wantErr       error
	}{
		{name: "anonymous", host: "host", want: publicModels},
		{
			name: "scoped key", host: "host", authorization: []string{"Bearer allowed-key"},
			want: []Model{publicModels[0], {ID: "coding", CreatedAt: 1}, publicModels[1]},
		},
		{name: "valid key without grant", host: "host", authorization: []string{"Bearer no-grant-key"}, want: publicModels},
		{name: "only wildcard", host: "wildcard", authorization: []string{"Bearer allowed-key"}, want: []Model{}},
		{name: "expired", host: "host", authorization: []string{"Bearer expired-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "other namespace", host: "host", authorization: []string{"Bearer other-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "empty header", host: "host", authorization: []string{""}, wantErr: ErrConsumerUnauthorized},
		{name: "duplicate header", host: "host", authorization: []string{"Bearer allowed-key", "Bearer allowed-key"}, wantErr: ErrConsumerUnauthorized},
		{name: "unknown host", host: "missing", wantErr: ErrModelRouteNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			models, err := config.ListModels(aidataplane.Entry{Port: 8080, HostName: tt.host}, ConsumerCredentials{Authorization: tt.authorization}, now)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ListModels() error = %v, want %v", err, tt.wantErr)
			}

			if diff := cmp.Diff(tt.want, models); diff != "" {
				t.Errorf("ListModels() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestConsumerKeyAuthorizationAndDecisionOrder(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, protectedRule := testResources()
	protectedRule.GetModelRule().RequireConsumerAuth = true

	unavailableRule := proto.CloneOf(protectedRule)
	unavailableRule.Name = "unavailable-rule"
	unavailableRule.GetModelRule().Origin.Name = "unavailable-route"
	unavailableRule.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "broken"},
	}}
	unavailableRule.GetModelRule().Outcome = &aidataplanev1.ModelRule_Unavailable{
		Unavailable: &emptypb.Empty{},
	}

	publicRule := proto.CloneOf(protectedRule)
	publicRule.Name = "public-rule"
	publicRule.GetModelRule().Origin.Name = "public-route"
	publicRule.GetModelRule().RequireConsumerAuth = false
	publicRule.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "open"},
	}}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	validPlaintext := "sk-ig-valid-team-a-secret"
	otherNSPlaintext := "sk-ig-other-namespace-secret"
	expiredPlaintext := "sk-ig-expired-secret"
	unrestrictedPlaintext := "sk-ig-unrestricted-secret"

	applyTestBatch(t, client,
		entry, protectedRule, unavailableRule, publicRule,
		testConsumerKey("team-a", "scoped", validPlaintext, "client-a", now.Add(time.Hour)),
		testModelAuthorization("team-a", "coding", "client-a", "coding"),
		testConsumerKey("team-b", "other", otherNSPlaintext, "client-a", time.Time{}),
		testConsumerKey("team-a", "expired", expiredPlaintext, "client-a", now),
		testConsumerKey("team-a", "broken-key", unrestrictedPlaintext, "broken-client", time.Time{}),
		testModelAuthorization("team-a", "unavailable-route", "broken-client"),
	)

	cfg, ok := client.Snapshot()
	if !ok {
		t.Fatal("Snapshot() = false, want true")
	}

	// 公开路由不校验密钥。
	entryKey := aidataplane.Entry{Port: 8080, HostName: "host"}
	if _, err := cfg.ResolveModel(entryKey, "open", ConsumerCredentials{}, now); err != nil {
		t.Fatalf("public route without auth error = %v, want nil", err)
	}

	// 未命中路由返回 404，不触发鉴权。
	if _, err := cfg.ResolveModel(entryKey, "unknown", ConsumerCredentials{}, now); !errors.Is(err, ErrModelRouteNotFound) {
		t.Errorf("unmatched model error = %v, want ErrModelRouteNotFound", err)
	}

	// 各类缺失或非法 Authorization / x-api-key Header 均返回 401。
	for _, creds := range []ConsumerCredentials{
		{},
		{Authorization: []string{""}},
		{Authorization: []string{"Basic dXNlcjpwYXNz"}},
		{Authorization: []string{"Bearer"}},
		{Authorization: []string{"Bearer   "}},
		{Authorization: []string{"Bearer a b"}},
		{Authorization: []string{"Bearer " + validPlaintext, "Bearer " + validPlaintext}},
		{Authorization: []string{"Bearer sk-ig-unknown"}},
		{Authorization: []string{"Bearer " + otherNSPlaintext}},
		{Authorization: []string{"Bearer " + expiredPlaintext}},
		{APIKey: []string{""}},
		{APIKey: []string{"a b"}},
		{APIKey: []string{validPlaintext, validPlaintext}},
	} {
		_, err := cfg.ResolveModel(entryKey, "coding", creds, now)
		if !errors.Is(err, ErrConsumerUnauthorized) {
			t.Errorf("ResolveModel(%+v) error = %v, want ErrConsumerUnauthorized", creds, err)
		}

		if err != nil && (strings.Contains(err.Error(), validPlaintext) || strings.Contains(err.Error(), otherNSPlaintext)) {
			t.Errorf("error leaked plaintext key: %v", err)
		}
	}

	// 大小写不敏感的 Bearer 前缀与白名单匹配放行；x-api-key 同样支持直接校验。
	backend, err := cfg.ResolveModel(entryKey, "coding", ConsumerCredentials{Authorization: []string{"bearer " + validPlaintext}}, now)
	if err != nil {
		t.Fatalf("valid consumer key error = %v, want nil", err)
	}

	if len(backend.Targets) != 1 || backend.Targets[0].ModelNameOverride != "code-v2" {
		t.Errorf("backend.Targets = %+v, want code-v2", backend.Targets)
	}

	if _, err := cfg.ResolveModel(entryKey, "coding", ConsumerCredentials{APIKey: []string{validPlaintext}}, now); err != nil {
		t.Fatalf("valid x-api-key consumer key error = %v, want nil", err)
	}

	// 后端不可用时，决策顺序仍为 401 -> 403 -> 503。
	if _, err := cfg.ResolveModel(entryKey, "broken", ConsumerCredentials{}, now); !errors.Is(err, ErrConsumerUnauthorized) {
		t.Errorf("unavailable route without auth error = %v, want ErrConsumerUnauthorized", err)
	}

	if _, err := cfg.ResolveModel(entryKey, "broken", ConsumerCredentials{Authorization: []string{"Bearer " + validPlaintext}}, now); !errors.Is(err, ErrConsumerForbidden) {
		t.Errorf("unavailable route disallowed model error = %v, want ErrConsumerForbidden", err)
	}

	if _, err := cfg.ResolveModel(entryKey, "broken", ConsumerCredentials{Authorization: []string{"Bearer " + unrestrictedPlaintext}}, now); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("unavailable route authorized key error = %v, want ErrModelBackendUnavailable", err)
	}
}

func TestConsumerKeyDeltaUpdatesAndValidation(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().RequireConsumerAuth = true
	plaintext := "sk-ig-delta-secret"
	keyResource := testConsumerKey("team-a", "key-old", plaintext, "client-a", time.Time{})
	grant := testModelAuthorization("team-a", "coding", "client-a", "coding")
	applyTestBatch(t, client, entry, rule, keyResource, grant)
	first, _ := client.Snapshot()

	// 相同内容的版本变化不替换快照。
	unchanged := testBatch(t, keyResource)
	unchanged.Resources[0].Version = "v-same"
	if err := client.apply(unchanged); err != nil {
		t.Fatalf("apply unchanged consumer key: %v", err)
	}

	if current, _ := client.Snapshot(); current != first {
		t.Error("unchanged consumer key replaced accepted Snapshot")
	}

	// 调整授权独立发布。
	updatedGrant := testModelAuthorization("team-a", "coding", "client-a", "other")
	applyTestBatch(t, client, updatedGrant)
	updated, _ := client.Snapshot()
	if updated == first {
		t.Fatal("updated route authorization did not publish a new Snapshot")
	}

	entryKey := aidataplane.Entry{Port: 8080, HostName: "host"}
	if _, err := updated.ResolveModel(entryKey, "coding", ConsumerCredentials{Authorization: []string{"Bearer " + plaintext}}, time.Now()); !errors.Is(err, ErrConsumerForbidden) {
		t.Errorf("updated allowlist error = %v, want ErrConsumerForbidden", err)
	}

	// 旧快照保持不可变。
	if _, err := first.ResolveModel(entryKey, "coding", ConsumerCredentials{Authorization: []string{"Bearer " + plaintext}}, time.Now()); err != nil {
		t.Errorf("previous immutable snapshot error = %v, want nil", err)
	}

	// 重复哈希批次被整批拒绝，保留当前有效快照。
	duplicate := testConsumerKey("team-a", "key-dup", plaintext, "client-a", time.Time{})
	if err := client.apply(testBatch(t, duplicate)); err == nil {
		t.Fatal("duplicate consumer key hash in same namespace was accepted")
	}

	if current, _ := client.Snapshot(); current != updated {
		t.Error("rejected duplicate consumer key batch replaced accepted Snapshot")
	}

	// 长度或编码错误的摘要都不能进入密钥索引。
	for _, hash := range []string{"aa", strings.Repeat("a", 66), strings.Repeat("z", 64)} {
		corrupt := testConsumerKey("team-a", "key-corrupt", plaintext, "client-a", time.Time{})
		corrupt.GetConsumerKey().KeyHash = hash
		if err := client.apply(testBatch(t, corrupt)); err == nil {
			t.Fatalf("consumer key with invalid digest %q was accepted", hash)
		}
	}

	// 删除后立即失效。
	removal := testBatch(t)
	removal.RemovedResources = []string{keyResource.Name}
	if err := client.apply(removal); err != nil {
		t.Fatalf("remove consumer key: %v", err)
	}

	afterRemoval, _ := client.Snapshot()
	if _, err := afterRemoval.ResolveModel(entryKey, "coding", ConsumerCredentials{Authorization: []string{"Bearer " + plaintext}}, time.Now()); !errors.Is(err, ErrConsumerUnauthorized) {
		t.Errorf("removed consumer key error = %v, want ErrConsumerUnauthorized", err)
	}
}

func TestConsumerKeyRotationAndSameModelRouteIsolation(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, allowedRule := testResources()
	allowedRule.GetModelRule().RequireConsumerAuth = true

	otherEntry := proto.CloneOf(entry)
	otherEntry.Name = "other-entry"
	otherEntry.GetEntry().Port = 8081
	otherRule := proto.CloneOf(allowedRule)
	otherRule.Name = "other-rule"
	otherRule.GetModelRule().Origin.Name = "other-route"
	otherRule.GetModelRule().EntryRefs[0].Port = 8081

	oldKey := testConsumerKey("team-a", "old", "old-key", "client-a", time.Time{})
	newKey := testConsumerKey("team-a", "new", "new-key", "client-a", time.Time{})
	grant := testModelAuthorization("team-a", "coding", "client-a")
	applyTestBatch(t, client, entry, allowedRule, otherEntry, otherRule, oldKey, grant)
	applyTestBatch(t, client, newKey)

	entry8080 := aidataplane.Entry{Port: 8080, HostName: "host"}
	entry8081 := aidataplane.Entry{Port: 8081, HostName: "host"}
	config, _ := client.Snapshot()
	for _, token := range []string{"Bearer old-key", "Bearer new-key"} {
		if _, err := config.ResolveModel(entry8080, "coding", ConsumerCredentials{Authorization: []string{token}}, time.Now()); err != nil {
			t.Fatalf("authorized route with either key: %v", err)
		}

		if _, err := config.ResolveModel(entry8081, "coding", ConsumerCredentials{Authorization: []string{token}}, time.Now()); !errors.Is(err, ErrConsumerForbidden) {
			t.Fatalf("same model on ungranted route error = %v, want ErrConsumerForbidden", err)
		}
	}

	removal := testBatch(t)
	removal.RemovedResources = []string{oldKey.Name}
	if err := client.apply(removal); err != nil {
		t.Fatalf("remove old key: %v", err)
	}

	config, _ = client.Snapshot()
	if _, err := config.ResolveModel(entry8080, "coding", ConsumerCredentials{Authorization: []string{"Bearer new-key"}}, time.Now()); err != nil {
		t.Fatalf("new key lost permission after old key removal: %v", err)
	}
}

func TestAuthenticationUpdatesOnlyDependentViews(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationPrefix = "Bearer "
	otherEntry, otherRule := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	otherRule.Name, otherRule.GetModelRule().EntryRefs[0].HostName = "other-rule", "other-host"
	fallback := proto.CloneOf(rule)
	fallback.Name = "fallback"
	fallback.GetModelRule().Origin.Name = "fallback"
	fallback.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}}
	fallback.GetModelRule().GetTargets().GetTargets()[0].AuthenticationRef = ""
	fallback.GetModelRule().GetTargets().GetTargets()[0].AuthenticationHeader = ""
	fallback.GetModelRule().GetTargets().GetTargets()[0].AuthenticationPrefix = ""
	mcpEntry, _ := testResources()
	mcpEntry.Name, mcpEntry.GetEntry().HostName = "mcp-entry", "mcp-host"
	mcp := testAuthenticatedMCPRoute(rule)
	mcp.GetMcpRoute().EntryRefs[0].HostName = "mcp-host"
	mcpFallback := proto.CloneOf(mcp)
	mcpFallback.Name = "mcp-fallback"
	mcpFallback.GetMcpRoute().Origin.Name = "z-fallback"
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationRef = ""
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationHeader = ""
	mcpFallback.GetMcpRoute().GetTargets()[0].GetEndpoint().AuthenticationPrefix = ""
	applyTestBatch(t, client, entry, rule, fallback, otherEntry, otherRule, mcpEntry, mcp, mcpFallback)
	missing, _ := client.Snapshot()

	if _, err := missing.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("missing authentication error = %v, want unavailable without fallback", err)
	}

	authentication := testAuthentication("sk-first")
	applyTestBatch(t, client, authentication)
	first, _ := client.Snapshot()
	assertModelAuthorization(t, first, "Bearer sk-first")
	assertMCPAuthentication(t, first, "Token sk-first")

	authentication.GetAuthentication().ApiKey = "sk-rotated"
	applyTestBatch(t, client, authentication)
	rotated, _ := client.Snapshot()
	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	assertMCPAuthentication(t, rotated, "Token sk-rotated")
	assertMCPAuthentication(t, first, "Token sk-first")
	assertModelAuthorization(t, first, "Bearer sk-first")
	if _, err := rotated.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "other-host"}, "coding", ConsumerCredentials{}, time.Now()); err != nil {
		t.Errorf("unrelated entry failed after credential rotation: %v", err)
	}

	unchanged := testBatch(t, authentication)
	unchanged.Resources[0].Version = "same-content-new-version"
	if err := client.apply(unchanged); err != nil {
		t.Fatalf("apply identical credential: %v", err)
	}

	if current, _ := client.Snapshot(); current != rotated {
		t.Error("identical credential replaced the accepted snapshot")
	}

	removal := testBatch(t)
	removal.RemovedResources = []string{authentication.Name}
	if err := client.apply(removal); err != nil {
		t.Fatalf("remove authentication: %v", err)
	}

	removed, _ := client.Snapshot()
	if _, err := removed.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("removed authentication error = %v, want unavailable without fallback", err)
	}

	route, err := removed.ResolveMCP(aidataplane.Entry{Port: 8080, HostName: "mcp-host"}, "/mcp", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if target, ok := route.TargetForPrefix("target-0"); !ok || !target.Unavailable {
		t.Errorf("TargetForPrefix after credential removal = (%+v, %t), want unavailable", target, ok)
	}

	assertModelAuthorization(t, rotated, "Bearer sk-rotated")
	applyTestBatch(t, client, authentication)
	restored, _ := client.Snapshot()
	assertModelAuthorization(t, restored, "Bearer sk-rotated")
	assertMCPAuthentication(t, restored, "Token sk-rotated")
}

func TestMultiTargetPartialSecretRemovalKeepsHealthyTarget(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	primary := rule.GetModelRule().GetTargets().GetTargets()[0]
	primary.AuthenticationRef = "authentication/team-a/primary-key"
	primary.AuthenticationHeader = "x-api-key"
	primary.AuthenticationPrefix = ""
	primary.Weight = 70
	primary.Priority = 0

	backup := &aidataplanev1.ModelTarget{
		BindingName:        "backup-binding",
		Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
		ModelNameOverride:  "deepseek-reasoner",
		NetworkBackendName: "backup-network",
		TargetName:         "target-backup",
		Weight:             30,
		Priority:           1,
	}
	rule.GetModelRule().GetTargets().Targets = append(rule.GetModelRule().GetTargets().Targets, backup)

	primaryAuth := &aidataplanev1.Resource{
		Name:    "authentication/team-a/primary-key",
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{ApiKey: "sk-primary"}},
	}

	applyTestBatch(t, client, entry, rule, primaryAuth)
	view, _ := client.Snapshot()
	resolved, err := view.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || len(resolved.Targets) != 2 {
		t.Fatalf("ResolveModel(both healthy) = (%+v, %v), want 2 targets", resolved, err)
	}

	removal := testBatch(t)
	removal.RemovedResources = []string{primaryAuth.Name}
	if err := client.apply(removal); err != nil {
		t.Fatalf("remove primary authentication: %v", err)
	}

	degraded, _ := client.Snapshot()
	resolved, err = degraded.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now())
	if err != nil || len(resolved.Targets) != 1 || resolved.Targets[0].TargetName != "target-backup" {
		t.Fatalf("ResolveModel(primary secret deleted) = (%+v, %v), want single healthy backup target", resolved, err)
	}
}

func TestAuthenticationRejectsInvalidBatchAndPreservesState(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationPrefix = "Bearer "
	applyTestBatch(t, client, entry, rule, testAuthentication("sk-first"))
	previous, _ := client.Snapshot()
	invalid := testAuthentication("invalid\r\nheader")

	if err := client.apply(testBatch(t, invalid)); err == nil {
		t.Fatal("invalid authentication was accepted")
	}

	current, _ := client.Snapshot()
	if current != previous {
		t.Error("rejected credential changed the current snapshot")
	}

	assertModelAuthorization(t, current, "Bearer sk-first")
}

func TestAuthenticationSurvivesRuleReplacement(t *testing.T) {
	client := NewClient(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationPrefix = "Bearer "
	applyTestBatch(t, client, entry, rule, testAuthentication("sk-first"))
	replacement := proto.CloneOf(rule)
	replacement.Name = "replacement-rule"
	batch := testBatch(t, replacement)
	batch.RemovedResources = []string{rule.Name}

	if err := client.apply(batch); err != nil {
		t.Fatalf("replace rule with the same authentication: %v", err)
	}

	applyTestBatch(t, client, testAuthentication("sk-rotated"))
	current, _ := client.Snapshot()
	assertModelAuthorization(t, current, "Bearer sk-rotated")
}

func TestAuthenticationNACKDoesNotExposeCredential(t *testing.T) {
	entry, rule := testResources()
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationRef = "authentication/team-a/key"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationHeader = "Authorization"
	rule.GetModelRule().GetTargets().GetTargets()[0].AuthenticationPrefix = "Bearer "
	initial := testBatch(t, entry, rule, testAuthentication("sk-first"))
	bad := testBatch(t, testAuthentication("private-credential\ninjected"))
	stream := &feedbackStream{responses: []*discoveryv3.DeltaDiscoveryResponse{initial, bad}}
	client := NewClient(&feedbackClient{stream: stream}, "test", slog.New(slog.DiscardHandler))

	accepted, err := client.runStream(t.Context())
	if !accepted || err == nil || len(stream.feedback) != 3 {
		t.Fatal("invalid credential did not produce a NACK after the initial ACK")
	}

	nack := stream.feedback[2]
	diagnostic := nack.GetErrorDetail().GetMessage()
	if strings.Contains(err.Error(), "private-credential") || strings.Contains(diagnostic, "private-credential") ||
		!strings.Contains(diagnostic, "invalid_authentication_payload") {
		t.Error("credential rejection exposed sensitive validation details")
	}

	current, _ := client.Snapshot()
	assertModelAuthorization(t, current, "Bearer sk-first")
}

func TestAggregatedMCPAuthenticationUpdatesTargetsIndependently(t *testing.T) {
	client := NewClient(nil, "test", slog.New(slog.DiscardHandler))
	entry, rule := testResources()
	otherEntry, _ := testResources()
	otherEntry.Name, otherEntry.GetEntry().HostName = "other-entry", "other-host"
	resource := testAuthenticatedMCPRoute(rule)
	route := resource.GetMcpRoute()
	first := route.Targets[0]
	first.ToolPrefix = "github"
	second := proto.CloneOf(first)
	second.ToolPrefix = "jira"
	second.GetEndpoint().AuthenticationRef = "authentication/team-a/jira"
	shared := proto.CloneOf(first)
	shared.ToolPrefix = "shared"
	route.Targets = append(route.Targets, second, shared)
	key := testAuthentication("github-key")
	jira := testAuthentication("jira-key")
	jira.Name = second.GetEndpoint().AuthenticationRef
	applyTestBatch(t, client, entry, otherEntry, resource, key, jira)
	initial, _ := client.Snapshot()

	check := func(view *Snapshot, prefix, value string, unavailable bool) {
		t.Helper()
		resolved, err := view.ResolveMCP(aidataplane.Entry{Port: 8080, HostName: "host"}, "/mcp", nil, time.Now())
		if err != nil || len(resolved.Targets) != 3 {
			t.Fatalf("ResolveMCP(aggregate) = route %q, error %v, want three targets", resolved.RouteName, err)
		}

		target, ok := resolved.TargetForPrefix(prefix)
		header := make(http.Header)
		target.ApplyAuthentication(header)
		if !ok || target.Unavailable != unavailable || header.Get("X-API-Key") != value {
			t.Errorf("target %s found/unavailable/matching credential = %t/%t/%t, want true/%t/true", prefix, ok, target.Unavailable, header.Get("X-API-Key") == value, unavailable)
		}
	}

	check(initial, "github", "Token github-key", false)
	check(initial, "jira", "Token jira-key", false)
	jira.GetAuthentication().ApiKey = "jira-rotated"
	applyTestBatch(t, client, jira)
	rotated, _ := client.Snapshot()
	check(rotated, "github", "Token github-key", false)
	check(rotated, "jira", "Token jira-rotated", false)
	check(initial, "jira", "Token jira-key", false)

	removal := testBatch(t)
	removal.RemovedResources = []string{key.Name}
	if err := client.apply(removal); err != nil {
		t.Fatalf("apply remove github authentication: %v", err)
	}

	removed, _ := client.Snapshot()
	check(removed, "github", "", true)
	check(removed, "shared", "", true)
	check(removed, "jira", "Token jira-rotated", false)
	if _, ok := removed.entries[aidataplane.Entry{Port: 8080, HostName: "other-host"}]; !ok {
		t.Error("unrelated entry missing after authentication changes")
	}

	changed := proto.CloneOf(resource)
	changed.GetMcpRoute().Targets = changed.GetMcpRoute().Targets[1:2]
	applyTestBatch(t, client, changed)
	afterChange, _ := client.Snapshot()
	resolved, err := afterChange.ResolveMCP(aidataplane.Entry{Port: 8080, HostName: "host"}, "/mcp", nil, time.Now())
	if err != nil || len(resolved.Targets) != 1 {
		t.Errorf("ResolveMCP(after target removal) = (%+v, %v), want 1 remaining target", resolved, err)
	}
}

func testResources() (*aidataplanev1.Resource, *aidataplanev1.Resource) {
	return &aidataplanev1.Resource{Name: "entry", Payload: &aidataplanev1.Resource_Entry{Entry: &aidataplanev1.Entry{Port: 8080, HostName: "host"}}},
		&aidataplanev1.Resource{Name: "rule", Payload: &aidataplanev1.Resource_ModelRule{ModelRule: &aidataplanev1.ModelRule{
			EntryRefs: []*aidataplanev1.EntryReference{{Port: 8080, HostName: "host"}},
			Origin:    &aidataplanev1.Origin{Namespace: "team-a", Name: "coding", CreationTime: timestamppb.New(time.Unix(1, 0))},
			Matches:   []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_Exact{Exact: "coding"}}},
			Outcome: &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{Targets: []*aidataplanev1.ModelTarget{{
				BindingName: "binding", Schema: &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
				ModelNameOverride: "code-v2", NetworkBackendName: "network", TargetName: "target-v2", Weight: 1,
			}}}},
		}}}
}

func testBatch(t *testing.T, resources ...*aidataplanev1.Resource) *discoveryv3.DeltaDiscoveryResponse {
	t.Helper()
	response := &discoveryv3.DeltaDiscoveryResponse{TypeUrl: aidataplane.ResourceType, Nonce: "nonce"}
	for _, resource := range resources {
		encoded, err := anypb.New(resource)
		if err != nil {
			t.Fatalf("anypb.New(test resource) error = %v", err)
		}

		response.Resources = append(response.Resources, &discoveryv3.Resource{Name: resource.Name, Version: cachev3.HashResource(encoded.Value), Resource: encoded})
	}

	return response
}

func applyTestBatch(t *testing.T, client *Client, resources ...*aidataplanev1.Resource) {
	t.Helper()
	if err := client.apply(testBatch(t, resources...)); err != nil {
		t.Fatalf("apply(test batch) error = %v", err)
	}

	if _, loaded := client.Snapshot(); !loaded {
		t.Fatal("Snapshot(valid batch) has no active snapshot")
	}
}

func testConsumerKey(
	namespace, name, plaintext string,
	consumerName string,
	expiresAt time.Time,
) *aidataplanev1.Resource {
	sum := sha256.Sum256([]byte(plaintext))
	key := &aidataplanev1.ConsumerKey{
		Namespace:    namespace,
		Name:         name,
		KeyHash:      hex.EncodeToString(sum[:]),
		ConsumerName: consumerName,
	}
	if !expiresAt.IsZero() {
		key.ExpiresAt = timestamppb.New(expiresAt)
	}

	return &aidataplanev1.Resource{
		Name:    "consumer-key/" + namespace + "/" + name,
		Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: key},
	}
}

func testModelAuthorization(namespace, routeName, consumerName string, models ...string) *aidataplanev1.Resource {
	return &aidataplanev1.Resource{
		Name: "model-authorization/" + namespace + "/" + routeName,
		Payload: &aidataplanev1.Resource_ModelRouteAuthorization{
			ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
				Namespace: namespace,
				RouteName: routeName,
				Grants:    []*aidataplanev1.ModelRouteGrant{{ConsumerName: consumerName, Models: models}},
			},
		},
	}
}

func testAuthentication(key string) *aidataplanev1.Resource {
	return &aidataplanev1.Resource{
		Name: "authentication/team-a/key",
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: key,
		}},
	}
}

func testAuthenticatedMCPRoute(rule *aidataplanev1.Resource) *aidataplanev1.Resource {
	model := proto.CloneOf(rule.GetModelRule())

	return &aidataplanev1.Resource{Name: "mcp", Payload: &aidataplanev1.Resource_McpRoute{McpRoute: &aidataplanev1.MCPRoute{
		EntryRefs: model.EntryRefs, Origin: model.Origin, Path: "/mcp",
		Targets: []*aidataplanev1.MCPTarget{{ToolPrefix: "target-0", Resolution: &aidataplanev1.MCPTarget_Endpoint{Endpoint: &aidataplanev1.MCPTargetEndpoint{
			NetworkBackendName: "network", BackendPath: "/stream", TargetName: "target",
			AuthenticationRef: "authentication/team-a/key", AuthenticationHeader: "X-API-Key", AuthenticationPrefix: "Token ",
		}}}},
	}}}
}

func assertMCPAuthentication(t *testing.T, config *Snapshot, want string) {
	t.Helper()
	backend, err := config.ResolveMCP(aidataplane.Entry{Port: 8080, HostName: "mcp-host"}, "/mcp", nil, time.Now())
	if err != nil {
		t.Fatalf("ResolveMCP(authenticated) error = %v, want nil", err)
	}

	header := http.Header{"X-Api-Key": {"forged"}}
	backend.Targets[0].ApplyAuthentication(header)
	if got := header.Values("X-API-Key"); len(got) != 1 || got[0] != want {
		t.Error("outbound MCP request does not carry exactly one captured credential")
	}
}

func assertModelAuthorization(t *testing.T, config *Snapshot, want string) {
	t.Helper()
	backend, err := config.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now())
	if err != nil {
		t.Fatalf("resolve authenticated model: %v", err)
	}

	header := make(http.Header)
	backend.Targets[0].ApplyAuthentication(header)
	if header.Get("Authorization") != want {
		t.Error("outbound Authorization does not match the captured credential")
	}
}

func TestSnapshotResolvesRouteAndConsumerRateLimitsByUID(t *testing.T) {
	entry, rule := testResources()
	rule.GetModelRule().RequireConsumerAuth = true
	rule.GetModelRule().RateLimit = &aidataplanev1.RateLimitConfig{
		FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
		Rules: []*aidataplanev1.RateLimitRule{
			{
				Name:   "route-rpm",
				Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
				Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
				Limit:  60,
			},
		},
	}

	mcpRoute := testAuthenticatedMCPRoute(rule)
	mcpRoute.GetMcpRoute().RequireConsumerAuth = true
	mcpRoute.GetMcpRoute().Grants = []*aidataplanev1.MCPRouteGrant{{ConsumerName: "alice"}}
	mcpRoute.GetMcpRoute().RateLimit = &aidataplanev1.RateLimitConfig{
		FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN,
		Rules: []*aidataplanev1.RateLimitRule{
			{
				Name:   "mcp-rps",
				Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
				Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND,
				Limit:  10,
			},
		},
	}

	keyV1 := testConsumerKey("team-a", "alice-key-1", "secret-v1", "alice", time.Time{})
	keyV1.GetConsumerKey().ConsumerUid = "uid-v1"
	keyV2 := testConsumerKey("team-a", "alice-key-2", "secret-v2", "alice", time.Time{})
	keyV2.GetConsumerKey().ConsumerUid = "uid-v2"

	consumerLimit := &aidataplanev1.Resource{
		Name: "consumer-rate-limit/team-a/alice",
		Payload: &aidataplanev1.Resource_ConsumerRateLimit{
			ConsumerRateLimit: &aidataplanev1.ConsumerRateLimit{
				Namespace:   "team-a",
				ConsumerUid: "uid-v1",
				RateLimit: &aidataplanev1.RateLimitConfig{
					FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
					Rules: []*aidataplanev1.RateLimitRule{
						{
							Name:   "consumer-rpm",
							Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
							Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
							Limit:  30,
						},
					},
				},
			},
		},
	}

	client := NewClient(nil, "test", slog.New(slog.DiscardHandler))
	applyTestBatch(
		t,
		client,
		entry,
		rule,
		mcpRoute,
		testAuthentication("upstream-secret"),
		testModelAuthorization("team-a", "coding", "alice", "coding"),
		keyV1,
		keyV2,
		consumerLimit,
	)

	snapshot, _ := client.Snapshot()
	hostEntry := aidataplane.Entry{Port: 8080, HostName: "host"}

	backendV1, err := snapshot.ResolveModel(hostEntry, "coding", ConsumerCredentials{Authorization: []string{"Bearer secret-v1"}}, time.Now())
	if err != nil {
		t.Fatalf("ResolveModel(v1) error = %v", err)
	}

	if backendV1.RateLimit.Namespace != "team-a" || backendV1.RateLimit.RouteName != "coding" || backendV1.RateLimit.ConsumerUID != "uid-v1" {
		t.Errorf("ResolveModel(v1) identity = (%q, %q, %q), want (team-a, coding, uid-v1)",
			backendV1.RateLimit.Namespace, backendV1.RateLimit.RouteName, backendV1.RateLimit.ConsumerUID)
	}

	wantRouteLimit := &RateLimit{
		FailClosed: true,
		Rules:      []RateLimitRule{{Name: "route-rpm", Metric: RateLimitMetricRequests, Window: RateLimitWindowMinute, Limit: 60}},
	}
	if diff := cmp.Diff(wantRouteLimit, backendV1.RateLimit.RouteLimit); diff != "" {
		t.Errorf("ResolveModel(v1) RouteLimit mismatch (-want +got):\n%s", diff)
	}

	wantConsumerLimit := &RateLimit{
		FailClosed: true,
		Rules:      []RateLimitRule{{Name: "consumer-rpm", Metric: RateLimitMetricRequests, Window: RateLimitWindowMinute, Limit: 30}},
	}
	if diff := cmp.Diff(wantConsumerLimit, backendV1.RateLimit.ConsumerLimit); diff != "" {
		t.Errorf("ResolveModel(v1) ConsumerLimit mismatch (-want +got):\n%s", diff)
	}

	// 同名但不同 UID 的 Consumer 不应命中旧 UID 的限流规则。
	backendV2, err := snapshot.ResolveModel(hostEntry, "coding", ConsumerCredentials{Authorization: []string{"Bearer secret-v2"}}, time.Now())
	if err != nil {
		t.Fatalf("ResolveModel(v2) error = %v", err)
	}

	if backendV2.RateLimit.ConsumerUID != "uid-v2" || backendV2.RateLimit.ConsumerLimit != nil {
		t.Errorf("ResolveModel(v2) = (uid=%q, consumerLimit=%+v), want uid-v2 and nil", backendV2.RateLimit.ConsumerUID, backendV2.RateLimit.ConsumerLimit)
	}

	resolvedMCP, err := snapshot.ResolveMCP(hostEntry, "/mcp", []string{"Bearer secret-v1"}, time.Now())
	if err != nil {
		t.Fatalf("ResolveMCP(v1) error = %v", err)
	}

	if resolvedMCP.RateLimit.Namespace != "team-a" || resolvedMCP.RateLimit.RouteName != "coding" || resolvedMCP.RateLimit.ConsumerUID != "uid-v1" {
		t.Errorf("ResolveMCP(v1) identity = (%q, %q, %q), want (team-a, coding, uid-v1)",
			resolvedMCP.RateLimit.Namespace, resolvedMCP.RateLimit.RouteName, resolvedMCP.RateLimit.ConsumerUID)
	}

	wantMCPLimit := &RateLimit{
		FailClosed: false,
		Rules:      []RateLimitRule{{Name: "mcp-rps", Metric: RateLimitMetricRequests, Window: RateLimitWindowSecond, Limit: 10}},
	}
	if diff := cmp.Diff(wantMCPLimit, resolvedMCP.RateLimit.RouteLimit); diff != "" {
		t.Errorf("ResolveMCP(v1) RouteLimit mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(wantConsumerLimit, resolvedMCP.RateLimit.ConsumerLimit); diff != "" {
		t.Errorf("ResolveMCP(v1) ConsumerLimit mismatch (-want +got):\n%s", diff)
	}

	// 重复的 ConsumerRateLimit 必须被拒绝。
	duplicate := proto.CloneOf(consumerLimit)
	duplicate.Name = "consumer-rate-limit/team-a/alice-dup"
	if err := client.apply(testBatch(t, duplicate)); err == nil {
		t.Fatal("apply(duplicate consumer rate limit) error = nil, want rejection")
	}
}
