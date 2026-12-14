package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestCompileAIGolden(t *testing.T) {
	snapshot := aiResourceSnapshot()
	before := resourceFixtures{
		gateways:    *snapshot.gateways.DeepCopy(),
		httpRoutes:  *snapshot.httpRoutes.DeepCopy(),
		backends:    *snapshot.backends.DeepCopy(),
		aiBackends:  *snapshot.aiBackends.DeepCopy(),
		modelRoutes: *snapshot.modelRoutes.DeepCopy(),
		mcpRoutes:   *snapshot.mcpRoutes.DeepCopy(),
		mcpBackends: *snapshot.mcpBackends.DeepCopy(),
	}
	golden, err := os.ReadFile("../../../pkg/aidataplane/testdata/v1.json")
	if err != nil {
		t.Fatalf("ReadFile(AI golden) error = %v", err)
	}

	var want aidataplane.Config
	if err := json.Unmarshal(golden, &want); err != nil {
		t.Fatalf("Unmarshal(AI golden) error = %v", err)
	}

	got, err := compileAI(snapshot.compiled())
	if err != nil {
		t.Fatalf("compileAI(golden) error = %v", err)
	}

	assertAIContent(t, want, got)

	if diff := cmp.Diff(before, snapshot, cmp.AllowUnexported(resourceFixtures{})); diff != "" {
		t.Errorf("compileAI(golden) changed snapshot (-want +got):\n%s", diff)
	}
}

func TestCompileAIModelOrderAndBindings(t *testing.T) {
	snapshot := aiResourceSnapshot()
	snapshot.gateways.Items[0].Spec.Listeners = append(snapshot.gateways.Items[0].Spec.Listeners, listener("other", 9090, ""))
	route := &snapshot.modelRoutes.Items[0]
	route.Spec.ParentRefs = []gatewayv1alpha1.ParentReference{{Name: "public"}, {Name: "public", SectionName: "api"}}
	route.Spec.Rules[0].Matches = append(route.Spec.Rules[0].Matches,
		gatewayv1alpha1.ModelRouteMatch{},
		gatewayv1alpha1.ModelRouteMatch{Headers: []gatewayv1alpha1.HTTPHeaderMatch{{Name: "X-AI-EG-Model", Value: "other"}}},
	)
	route.Spec.Rules = append(route.Spec.Rules, gatewayv1alpha1.ModelRouteRule{
		BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "model-service", ModelNameOverride: "another"}},
	})
	older := *route.DeepCopy()
	older.Name = "all"
	older.CreationTimestamp = metav1.Unix(0, 0)
	older.Spec.Rules = []gatewayv1alpha1.ModelRouteRule{{BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "model-service"}}}}
	snapshot.modelRoutes.Items = append(snapshot.modelRoutes.Items, older)

	got := compiledAIConfig(t, snapshot)

	if len(got.Listeners) != 2 || got.Listeners[0].Port != 8080 || got.Listeners[1].Port != 9090 {
		t.Fatalf("encodeTestAI(multiple listeners) listeners = %+v, want ports 8080 and 9090", got.Listeners)
	}

	wantNames := []string{
		"team-a/coding/rule/0/match/0",
		"team-a/coding/rule/0/match/2",
		"team-a/all/rule/0/match/0",
		"team-a/coding/rule/0/match/1",
		"team-a/coding/rule/1/match/0",
	}
	for _, listener := range got.Listeners {
		if len(listener.Hosts) != 1 {
			t.Fatalf("encodeTestAI(listener %d) hosts = %+v, want one host", listener.Port, listener.Hosts)
		}

		routes := listener.Hosts[0].ModelRoutes
		var names []string
		for _, route := range routes {
			names = append(names, route.Name)
		}

		if diff := cmp.Diff(wantNames, names); diff != "" {
			t.Fatalf("encodeTestAI(listener %d) model order mismatch (-want +got):\n%s", listener.Port, diff)
		}

		if len(routes[0].Targets) != 1 || len(routes[1].Targets) != 1 || len(routes[3].Targets) != 1 ||
			routes[0].Targets[0].BackendName != routes[1].Targets[0].BackendName ||
			routes[0].Targets[0].BackendName != routes[3].Targets[0].BackendName {
			t.Errorf("encodeTestAI(listener %d) split one rule into different backend bindings: %+v", listener.Port, routes)
		}

		if diff := cmp.Diff([]aidataplane.HeaderMatch{{Name: "x-ai-eg-model", Type: aidataplane.HeaderMatchExact, Value: "other"}}, routes[1].Headers); diff != "" {
			t.Errorf("encodeTestAI(case-insensitive header and default type) mismatch (-want +got):\n%s", diff)
		}
	}

	wantOverrides := map[string]string{
		"team-a/model-service/route/all/rule/0/ref/0":    "",
		"team-a/model-service/route/coding/rule/0/ref/0": "code-v2",
		"team-a/model-service/route/coding/rule/1/ref/0": "another",
	}
	gotOverrides := make(map[string]string)
	for _, backend := range got.Backends {
		gotOverrides[backend.Name] = *backend.ModelNameOverride
	}

	if len(got.Backends) != 3 || len(got.NetworkBackends) != 2 {
		t.Errorf("encodeTestAI(shared references) backend/network counts = %d/%d, want 3/2", len(got.Backends), len(got.NetworkBackends))
	}

	if diff := cmp.Diff(wantOverrides, gotOverrides); diff != "" {
		t.Errorf("encodeTestAI(per-rule overrides) mismatch (-want +got):\n%s", diff)
	}
}

func TestCompileAIDefaults(t *testing.T) {
	snapshot := aiResourceSnapshot()
	snapshot.aiBackends.Items[0].Spec.Schema.Prefix = ""
	snapshot.mcpRoutes.Items[0].Spec.Path = nil
	snapshot.mcpBackends.Items[0].Spec.Path = nil
	snapshot.modelRoutes.Items[0].Spec.Rules[0].BackendRefs[0].ModelNameOverride = ""

	got := compiledAIConfig(t, snapshot)

	if got.Backends[0].Schema.Prefix != "/v1" || *got.Backends[0].ModelNameOverride != "" {
		t.Errorf("encodeTestAI(default model binding) backend = %+v, want /v1 and empty override", got.Backends[0])
	}

	mcp := got.Listeners[0].Hosts[0].MCPRoutes[0]
	if mcp.Path != "/mcp" || mcp.Targets[0].BackendPath != "/mcp" {
		t.Errorf("encodeTestAI(default MCP paths) route = %+v, want /mcp paths", mcp)
	}

	snapshot.aiBackends.Items[0].Spec.Schema.Prefix = "v2/"
	snapshot.mcpRoutes.Items[0].Spec.Path = new("/entry/")
	snapshot.mcpBackends.Items[0].Spec.Path = new("/stream/")

	got = compiledAIConfig(t, snapshot)

	if got.Backends[0].Schema.Prefix != "/v2/" || got.Listeners[0].Hosts[0].MCPRoutes[0].Path != "/entry/" || got.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0].BackendPath != "/stream/" {
		t.Errorf("encodeTestAI(explicit paths) = %+v, want original prefixes and trailing slashes", got)
	}
}

func TestCompileAIUnavailableBackends(t *testing.T) {
	tests := []struct {
		name             string
		change           func(*resourceFixtures)
		modelUnavailable bool
		mcpUnavailable   bool
	}{
		{
			name: "missing AIBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.aiBackends.Items = nil
			},
			modelUnavailable: true,
		},
		{
			name: "deleting AIBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.aiBackends.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			modelUnavailable: true,
		},
		{
			name: "other namespace AIBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.aiBackends.Items[0].Namespace = "team-b"
			},
			modelUnavailable: true,
		},
		{
			name: "missing MCPBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpBackends.Items = nil
			},
			mcpUnavailable: true,
		},
		{
			name: "deleting MCPBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpBackends.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			mcpUnavailable: true,
		},
		{
			name: "other namespace MCPBackend",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpBackends.Items[0].Namespace = "team-b"
			},
			mcpUnavailable: true,
		},
		{
			name: "missing network",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items = nil
			},
			modelUnavailable: true,
			mcpUnavailable:   true,
		},
		{
			name: "deleting model network",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			modelUnavailable: true,
		},
		{
			name: "other namespace model network",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items[0].Namespace = "team-b"
			},
			modelUnavailable: true,
		},
		{
			name: "deleting MCP network",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items[1].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			mcpUnavailable: true,
		},
		{
			name: "other namespace MCP network",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items[1].Namespace = "team-b"
			},
			mcpUnavailable: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := aiResourceSnapshot()
			want := compiledAIConfig(t, snapshot)
			tt.change(&snapshot)
			if tt.modelUnavailable {
				want.Listeners[0].Hosts[0].ModelRoutes[0].Targets = []aidataplane.ModelRouteTarget{}
				want.Backends = []aidataplane.Backend{}
				want.NetworkBackends = slices.DeleteFunc(want.NetworkBackends, func(backend aidataplane.NetworkBackend) bool {
					return backend.Name == "team-a/model-network"
				})
			}

			if tt.mcpUnavailable {
				want.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0] = aidataplane.MCPRouteTarget{}
				want.NetworkBackends = slices.DeleteFunc(want.NetworkBackends, func(backend aidataplane.NetworkBackend) bool {
					return backend.Name == "team-a/tools-network"
				})
			}

			got := compiledAIConfig(t, snapshot)

			assertAIContent(t, want, got)
		})
	}
}

func TestCompileAIRouteRemoval(t *testing.T) {
	tests := []struct {
		name        string
		change      func(*resourceFixtures)
		removeModel bool
		removeMCP   bool
	}{
		{
			name: "empty",
			change: func(snapshot *resourceFixtures) {
				*snapshot = resourceFixtures{}
			},
			removeModel: true,
			removeMCP:   true,
		},
		{
			name: "deleting Gateway",
			change: func(snapshot *resourceFixtures) {
				snapshot.gateways.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			removeModel: true,
			removeMCP:   true,
		},
		{
			name: "other namespace Gateway",
			change: func(snapshot *resourceFixtures) {
				snapshot.gateways.Items[0].Namespace = "team-b"
			},
			removeModel: true,
			removeMCP:   true,
		},
		{
			name: "wrong section",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].Spec.ParentRefs[0].SectionName = "missing"
			},
			removeModel: true,
		},
		{
			name: "missing parent",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpRoutes.Items[0].Spec.ParentRefs[0].Name = "missing"
			},
			removeMCP: true,
		},
		{
			name: "deleting ModelRoute",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			removeModel: true,
		},
		{
			name: "deleting MCPRoute",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpRoutes.Items[0].DeletionTimestamp = new(metav1.Unix(3, 0))
			},
			removeMCP: true,
		},
		{
			name: "Gateway conflict",
			change: func(snapshot *resourceFixtures) {
				owner := *snapshot.gateways.Items[0].DeepCopy()
				owner.Name = "earlier"
				owner.CreationTimestamp = metav1.Unix(0, 0)
				snapshot.gateways.Items = append(snapshot.gateways.Items, owner)
			},
			removeModel: true,
			removeMCP:   true,
		},
		{
			name: "deleting Gateway releases listener",
			change: func(snapshot *resourceFixtures) {
				owner := *snapshot.gateways.Items[0].DeepCopy()
				owner.Name = "earlier"
				owner.CreationTimestamp = metav1.Unix(0, 0)
				owner.DeletionTimestamp = new(metav1.Unix(3, 0))
				snapshot.gateways.Items = append(snapshot.gateways.Items, owner)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := aiResourceSnapshot()
			want := compiledAIConfig(t, snapshot)
			tt.change(&snapshot)
			if tt.removeModel {
				want.Listeners[0].Hosts[0].ModelRoutes = []aidataplane.ModelRoute{}
				want.Backends = []aidataplane.Backend{}
				want.NetworkBackends = slices.DeleteFunc(want.NetworkBackends, func(backend aidataplane.NetworkBackend) bool {
					return backend.Name == "team-a/model-network"
				})
			}

			if tt.removeMCP {
				want.Listeners[0].Hosts[0].MCPRoutes = []aidataplane.MCPRoute{}
				want.NetworkBackends = slices.DeleteFunc(want.NetworkBackends, func(backend aidataplane.NetworkBackend) bool {
					return backend.Name == "team-a/tools-network"
				})
			}

			if tt.removeModel && tt.removeMCP {
				want.Listeners = []aidataplane.Listener{}
			}

			got := compiledAIConfig(t, snapshot)

			assertAIContent(t, want, got)
		})
	}
}

func TestCompileAIUnrelatedChanges(t *testing.T) {
	snapshot := aiResourceSnapshot()
	before := compiledAIConfig(t, snapshot)

	snapshot.gateways.Items[0].ResourceVersion = "new"
	snapshot.aiBackends.Items[0].Spec.DisplayName = "renamed"
	snapshot.modelRoutes.Items[0].Spec.DisplayName = "renamed"
	snapshot.modelRoutes.Items[0].Spec.Rules[0].Name = "renamed"
	snapshot.modelRoutes.Items[0].Status.Parents = []gatewayv1alpha1.RouteParentStatus{{ControllerName: "other"}}
	snapshot.mcpRoutes.Items[0].Spec.DisplayName = "renamed"
	idle := backendResource("http-only")
	idle.Namespace = "team-a"
	snapshot.backends.Items = append(snapshot.backends.Items, idle)
	snapshot.httpRoutes.Items = []gatewayv1alpha1.HTTPRoute{routeResource("ordinary", 1, "public", "api", "http-only", gatewayv1alpha1.PathMatchPrefix)}
	snapshot.gateways.Items[0].Spec.Listeners = append(snapshot.gateways.Items[0].Spec.Listeners, listener("http-only", 9090, ""))

	after := compiledAIConfig(t, snapshot)
	assertAIContent(t, before, after)
}

func TestCompileAISharedDataPlaneAndDeterminism(t *testing.T) {
	snapshot := aiResourceSnapshot()
	other := aiResourceSnapshot()
	other.gateways.Items[0].Namespace = "team-b"
	other.gateways.Items[0].Spec.Listeners[0].Hostname = "b.example.com"
	other.modelRoutes.Items[0].Namespace = "team-b"
	other.aiBackends.Items[0].Namespace = "team-b"
	other.aiBackends.Items[0].Spec.Schema.Prefix = "v2/"
	other.mcpRoutes.Items[0].Namespace = "team-b"
	other.mcpBackends.Items[0].Namespace = "team-b"
	for i := range other.backends.Items {
		other.backends.Items[i].Namespace = "team-b"
		other.backends.Items[i].Spec.Endpoints[0].Address = "b-" + other.backends.Items[i].Spec.Endpoints[0].Address
	}

	snapshot.gateways.Items = append(snapshot.gateways.Items, other.gateways.Items...)
	snapshot.modelRoutes.Items = append(snapshot.modelRoutes.Items, other.modelRoutes.Items...)
	snapshot.aiBackends.Items = append(snapshot.aiBackends.Items, other.aiBackends.Items...)
	snapshot.mcpRoutes.Items = append(snapshot.mcpRoutes.Items, other.mcpRoutes.Items...)
	snapshot.mcpBackends.Items = append(snapshot.mcpBackends.Items, other.mcpBackends.Items...)
	snapshot.backends.Items = append(snapshot.backends.Items, other.backends.Items...)
	snapshot.backends.Items[0].Spec.Endpoints = []gatewayv1alpha1.Endpoint{
		{Address: "z.example.com", Port: 8081, Weight: 2},
		{Address: "a.example.com", Port: 8082, Weight: 3},
		{Address: "a.example.com", Port: 8081, Weight: 1},
	}
	beforeEndpoints := slices.Clone(snapshot.backends.Items[0].Spec.Endpoints)

	got := compiledAIConfig(t, snapshot)

	if len(got.Listeners) != 1 || len(got.Listeners[0].Hosts) != 2 || len(got.Backends) != 2 || len(got.NetworkBackends) != 4 {
		t.Fatalf("encodeTestAI(shared data plane) = %+v, want one port, two hosts, two protocol bindings and four networks", got)
	}

	for i, namespace := range []string{"team-a", "team-b"} {
		host := got.Listeners[0].Hosts[i]
		binding := got.Backends[i]
		if len(host.ModelRoutes) != 1 || len(host.MCPRoutes) != 1 {
			t.Fatalf("encodeTestAI(%s) host = %+v, want one model and one MCP route", namespace, host)
		}

		wantBinding := namespace + "/model-service/route/coding/rule/0/ref/0"
		wantHost := "gateway/" + namespace + "/public/listener/api"
		if host.Name != wantHost || len(host.ModelRoutes[0].Targets) != 1 || host.ModelRoutes[0].Targets[0].BackendName != wantBinding ||
			binding.Name != wantBinding || binding.NetworkBackendName != namespace+"/model-network" {
			t.Errorf("encodeTestAI(%s) host/binding = %+v/%+v, want same-namespace references", namespace, host, binding)
		}

		if host.MCPRoutes[0].Targets[0].BackendName != namespace+"/tools-network" {
			t.Errorf("encodeTestAI(%s) MCP backend = %q, want same-namespace reference", namespace, host.MCPRoutes[0].Targets[0].BackendName)
		}
	}

	if got.Backends[1].Schema.Prefix != "/v2/" || got.NetworkBackends[2].Endpoints[0].Address != "b-model.internal.example" {
		t.Errorf("encodeTestAI(team-b) selected another namespace's schema or endpoints: %+v", got)
	}

	wantEndpoints := []aidataplane.Endpoint{
		{Address: "a.example.com", Port: 8081, Weight: 1},
		{Address: "a.example.com", Port: 8082, Weight: 3},
		{Address: "z.example.com", Port: 8081, Weight: 2},
	}
	if diff := cmp.Diff(wantEndpoints, got.NetworkBackends[0].Endpoints); diff != "" {
		t.Errorf("encodeTestAI(endpoint order) mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(beforeEndpoints, snapshot.backends.Items[0].Spec.Endpoints); diff != "" {
		t.Errorf("encodeTestAI() changed snapshot endpoints (-want +got):\n%s", diff)
	}

	for i := 0; i < 3; i++ {
		slices.Reverse(snapshot.gateways.Items)
		slices.Reverse(snapshot.modelRoutes.Items)
		slices.Reverse(snapshot.aiBackends.Items)
		slices.Reverse(snapshot.mcpRoutes.Items)
		slices.Reverse(snapshot.backends.Items)
		for j := range snapshot.backends.Items {
			slices.Reverse(snapshot.backends.Items[j].Spec.Endpoints)
		}

		repeated := compiledAIConfig(t, snapshot)
		assertAIContent(t, got, repeated)
	}
}

func TestCompileAIUnavailableHigherPriorityRoutes(t *testing.T) {
	snapshot := aiResourceSnapshot()
	catchAll := *snapshot.modelRoutes.Items[0].DeepCopy()
	catchAll.Name = "all"
	catchAll.CreationTimestamp = metav1.Unix(0, 0)
	catchAll.Spec.Rules[0].Matches = nil
	snapshot.modelRoutes.Items[0].Spec.Rules[0].BackendRefs[0].Name = "missing"
	snapshot.modelRoutes.Items = append(snapshot.modelRoutes.Items, catchAll)
	later := *snapshot.mcpRoutes.Items[0].DeepCopy()
	later.Name = "later"
	later.CreationTimestamp = metav1.Unix(2, 0)
	snapshot.mcpRoutes.Items[0].CreationTimestamp = metav1.Unix(1, 0)
	snapshot.mcpRoutes.Items[0].Spec.BackendRefs[0].Name = "missing"
	snapshot.mcpRoutes.Items = append(snapshot.mcpRoutes.Items, later)

	got := compiledAIConfig(t, snapshot)

	models := got.Listeners[0].Hosts[0].ModelRoutes
	if len(models) != 2 || models[0].Name != "team-a/coding/rule/0/match/0" ||
		len(models[0].Targets) != 0 || models[1].Name != "team-a/all/rule/0/match/0" || len(models[1].Targets) == 0 {
		t.Errorf("encodeTestAI(unavailable exact and valid catch-all) routes = %+v, want retained empty targets before valid catch-all", models)
	}

	mcp := got.Listeners[0].Hosts[0].MCPRoutes
	if len(mcp) != 2 || mcp[0].Name != "team-a/tools" || mcp[0].Targets[0].BackendName != "" ||
		mcp[1].Name != "team-a/later" || mcp[1].Targets[0].BackendName == "" {
		t.Errorf("encodeTestAI(unavailable first MCP route) routes = %+v, want both candidates in creation order", mcp)
	}
}

func TestCompileAIInvalidInputs(t *testing.T) {
	tests := []struct {
		name   string
		change func(*resourceFixtures)
	}{
		{
			name: "too many model targets",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].Spec.Rules[0].BackendRefs = make([]gatewayv1alpha1.AIBackendReference, 9)
			},
		},
		{
			name: "no model target",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].Spec.Rules[0].BackendRefs = nil
			},
		},
		{
			name: "too many MCP targets",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpRoutes.Items[0].Spec.BackendRefs = make([]gatewayv1alpha1.MCPBackendReference, 17)
			},
		},
		{
			name: "no MCP target",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpRoutes.Items[0].Spec.BackendRefs = nil
			},
		},
		{
			name: "unsupported schema",
			change: func(snapshot *resourceFixtures) {
				snapshot.aiBackends.Items[0].Spec.Schema.Name = "Unknown"
			},
		},
		{
			name: "unknown header",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].Spec.Rules[0].Matches[0].Headers[0].Name = "other"
			},
		},
		{
			name: "unknown match type",
			change: func(snapshot *resourceFixtures) {
				snapshot.modelRoutes.Items[0].Spec.Rules[0].Matches[0].Headers[0].Type = "RegularExpression"
			},
		},
		{
			name: "empty MCP path",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpRoutes.Items[0].Spec.Path = new("")
			},
		},
		{
			name: "empty upstream path",
			change: func(snapshot *resourceFixtures) {
				snapshot.mcpBackends.Items[0].Spec.Path = new("")
			},
		},
		{
			name: "empty endpoints",
			change: func(snapshot *resourceFixtures) {
				snapshot.backends.Items[0].Spec.Endpoints = nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := aiResourceSnapshot()
			tt.change(&snapshot)

			if _, err := compileAI(snapshot.compiled()); err == nil {
				t.Errorf("compileAI(%s) error = nil, want validation error", tt.name)
			}
		})
	}
}

func TestCompileAIPathError(t *testing.T) {
	snapshot := aiResourceSnapshot()
	snapshot.aiBackends.Items[0].Spec.Schema.Prefix = "/%zz"

	_, err := compileAI(snapshot.compiled())

	if _, ok := errors.AsType[*url.Error](err); !ok {
		t.Errorf("compileAI(prefix %%zz) error = %v, want wrapped *url.Error", err)
	}
}

// aiResourceSnapshot 对应共享契约 golden 的领域输入，不引入独立示例业务。

func TestCompileAIMCPModelPathConflicts(t *testing.T) {
	for _, entryPath := range []string{
		aidataplane.ModelChatCompletionsPath,
		aidataplane.ModelResponsesPath,
		aidataplane.ModelMessagesPath,
	} {
		t.Run(entryPath, func(t *testing.T) {
			snapshot := aiResourceSnapshot()
			snapshot.mcpRoutes.Items[0].Spec.Path = new(entryPath)

			other := aiResourceSnapshot()
			other.gateways.Items[0].Namespace = "team-b"
			other.gateways.Items[0].Spec.Listeners[0].Hostname = "other.example.com"
			for i := range other.backends.Items {
				other.backends.Items[i].Namespace = "team-b"
			}

			other.aiBackends.Items[0].Namespace = "team-b"
			other.modelRoutes.Items[0].Namespace = "team-b"
			other.mcpBackends.Items[0].Namespace = "team-b"
			other.mcpRoutes.Items[0].Namespace = "team-b"
			snapshot.gateways.Items = append(snapshot.gateways.Items, other.gateways.Items...)
			snapshot.backends.Items = append(snapshot.backends.Items, other.backends.Items...)
			snapshot.aiBackends.Items = append(snapshot.aiBackends.Items, other.aiBackends.Items...)
			snapshot.modelRoutes.Items = append(snapshot.modelRoutes.Items, other.modelRoutes.Items...)
			snapshot.mcpBackends.Items = append(snapshot.mcpBackends.Items, other.mcpBackends.Items...)
			snapshot.mcpRoutes.Items = append(snapshot.mcpRoutes.Items, other.mcpRoutes.Items...)

			compiled := snapshot.compiled()
			var accepted resolution
			accepted.selectGateways(compiled.gateways.Items)
			result, err := resolveAIForGateways(compiled, accepted.gateways)
			if err != nil {
				t.Fatalf("resolveAIForGateways(overlapping entries) error = %v, want isolated conflict", err)
			}

			teamAKey := client.ObjectKey{Namespace: "team-a", Name: "tools"}
			teamARef := listenerRef{gatewayKey: client.ObjectKey{Namespace: "team-a", Name: "public"}, listenerName: "api"}
			if msg := result.mcpConflicts[teamAKey][teamARef]; !strings.Contains(msg, "conflicts with model operations") {
				t.Errorf("mcpConflicts[team-a/tools] = %q, want path conflict diagnostic", msg)
			}

			config := result.buildConfig()
			hosts := config.Listeners[0].Hosts
			if len(hosts) != 2 || len(hosts[0].ModelRoutes) != 1 || len(hosts[0].MCPRoutes) != 0 {
				t.Errorf("team-a host = %+v, want model route preserved and conflicting MCP route excluded", hosts)
			}

			if len(hosts[1].MCPRoutes) != 1 || hosts[1].MCPRoutes[0].Name != "team-b/tools" {
				t.Errorf("team-b host = %+v, want sibling namespace MCP route preserved", hosts[1])
			}

			single := aiResourceSnapshot()
			single.mcpRoutes.Items[0].Spec.Path = new(entryPath)
			single.modelRoutes.Items = nil
			mcpOnly, err := compileAI(single.compiled())
			if err != nil {
				t.Fatalf("compileAI(MCP-only fixed path)=%v", err)
			}

			if mcpOnly.Listeners[0].Hosts[0].MCPRoutes[0].Path != entryPath {
				t.Fatal("MCP-only entry changed path")
			}
		})
	}
}

func aiResourceSnapshot() resourceFixtures {
	gw := gatewayResource("public", 1, listener("api", 8080, "gateway.example.com"))
	gw.Namespace = "team-a"
	modelNetwork := backendResource("model-network")
	modelNetwork.Namespace = "team-a"
	modelNetwork.Spec.Endpoints[0].Address = "model.internal.example"
	toolsNetwork := backendResource("tools-network")
	toolsNetwork.Namespace = "team-a"
	toolsNetwork.Spec.Endpoints[0].Address = "tools.internal.example"
	toolsNetwork.Spec.Endpoints[0].Port = 8082

	return resourceFixtures{
		gateways: gatewayv1alpha1.GatewayList{Items: []gatewayv1alpha1.Gateway{gw}},
		backends: gatewayv1alpha1.BackendList{Items: []gatewayv1alpha1.Backend{modelNetwork, toolsNetwork}},
		aiBackends: gatewayv1alpha1.AIBackendList{Items: []gatewayv1alpha1.AIBackend{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "model-service"},
			Spec: gatewayv1alpha1.AIBackendSpec{
				BackendRef: gatewayv1alpha1.BackendReference{Name: "model-network"},
				Schema:     gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/v1"},
			},
		}}},
		modelRoutes: gatewayv1alpha1.ModelRouteList{Items: []gatewayv1alpha1.ModelRoute{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "coding", CreationTimestamp: metav1.Unix(2, 0)},
			Spec: gatewayv1alpha1.ModelRouteSpec{
				ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "api"}},
				Rules: []gatewayv1alpha1.ModelRouteRule{{
					Matches: []gatewayv1alpha1.ModelRouteMatch{{
						Headers: []gatewayv1alpha1.HTTPHeaderMatch{{
							Name:  "x-ai-eg-model",
							Type:  gatewayv1alpha1.HeaderMatchExact,
							Value: "coding",
						}},
					}},
					BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "model-service", ModelNameOverride: "code-v2"}},
				}},
			},
		}}},
		mcpBackends: gatewayv1alpha1.MCPBackendList{Items: []gatewayv1alpha1.MCPBackend{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools-service"},
			Spec: gatewayv1alpha1.MCPBackendSpec{
				BackendRef: gatewayv1alpha1.BackendReference{Name: "tools-network"},
				Path:       new("/stream"),
			},
		}}},
		mcpRoutes: gatewayv1alpha1.MCPRouteList{Items: []gatewayv1alpha1.MCPRoute{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
			Spec: gatewayv1alpha1.MCPRouteSpec{
				ParentRefs:  []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "api"}},
				Path:        new("/mcp"),
				BackendRefs: []gatewayv1alpha1.MCPBackendReference{{Name: "tools-service", ToolPrefix: "tools-service"}},
			},
		}}},
	}
}

// compileAI 冷编译完整 AI 参考结果，供测试与增量路径比较；生产路径不调用它。
func compileAI(snapshot resources) (aidataplane.Config, error) {
	var accepted resolution
	accepted.selectGateways(snapshot.gateways.Items)

	c, err := resolveAIForGateways(snapshot, accepted.gateways)
	if err != nil {
		return aidataplane.Config{}, err
	}

	config := c.buildConfig()
	for _, backend := range snapshot.backends {
		if c.networkBackends[backend.ResourceName()] {
			config.NetworkBackends = append(config.NetworkBackends, backend.aiBackend())
		}
	}

	slices.SortFunc(config.NetworkBackends, func(a, b aidataplane.NetworkBackend) int { return strings.Compare(a.Name, b.Name) })

	if err := aidataplane.Validate(config); err != nil {
		return aidataplane.Config{}, fmt.Errorf("validate compiled AI configuration: %w", err)
	}

	return config, nil
}

func compiledAIConfig(t *testing.T, snapshot resourceFixtures) aidataplane.Config {
	t.Helper()

	config, err := compileAI(snapshot.compiled())
	if err != nil {
		t.Fatalf("compileAI() error = %v", err)
	}

	return config
}

func assertAIContent(t *testing.T, want, got aidataplane.Config) {
	t.Helper()

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("compileAI() content mismatch (-want +got):\n%s", diff)
	}
}
