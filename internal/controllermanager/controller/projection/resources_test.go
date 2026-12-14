package projection

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestAIBackendProjectionCopiesSecurityPolicyPrefix(t *testing.T) {
	backend := &gatewayv1alpha1.AIBackend{
		Spec: gatewayv1alpha1.AIBackendSpec{
			SecurityPolicy: &gatewayv1alpha1.UpstreamSecurityPolicy{
				Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
				APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
					SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "models-key"},
					Header:    "X-API-Key",
					Prefix:    ptr.To(""),
				},
			},
		},
	}

	policy := aiBackendToProjection(backend).SecurityPolicy
	if policy == nil || policy.Type != "APIKey" || policy.APIKey == nil || policy.APIKey.SecretName != "models-key" ||
		policy.APIKey.Header != "X-API-Key" || policy.APIKey.Prefix == nil || *policy.APIKey.Prefix != "" {
		t.Fatalf("projected policy = %+v, want X-API-Key with explicit empty prefix", policy)
	}

	*backend.Spec.SecurityPolicy.APIKey.Prefix = "Token "
	if got := *policy.APIKey.Prefix; got != "" {
		t.Errorf("projected prefix after source mutation = %q, want empty string", got)
	}
}

func TestMCPBackendProjectionPreservesPathAndOptionalPolicy(t *testing.T) {
	backend := &gatewayv1alpha1.MCPBackend{
		Spec: gatewayv1alpha1.MCPBackendSpec{
			BackendRef: gatewayv1alpha1.BackendReference{Name: "tools-network"},
			Path:       ptr.To("/tools/%2F/"),
			SecurityPolicy: &gatewayv1alpha1.UpstreamSecurityPolicy{
				Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
				APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
					SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "tools-key"},
					Prefix:    ptr.To("Token "),
				},
			},
		},
	}

	got := mcpBackendToProjection(backend)
	if got.BackendName != "tools-network" || got.Path != "/tools/%2F/" ||
		got.SecurityPolicy == nil || got.SecurityPolicy.APIKey == nil || got.SecurityPolicy.APIKey.SecretName != "tools-key" {
		t.Fatalf("MCPBackend projection = %+v, want network, escaped path and credential reference", got)
	}

	*backend.Spec.SecurityPolicy.APIKey.Prefix = "changed"
	if ptr.Deref(got.SecurityPolicy.APIKey.Prefix, "") != "Token " {
		t.Error("MCPBackend projection did not copy prefix")
	}

	if defaults := mcpBackendToProjection(&gatewayv1alpha1.MCPBackend{}); defaults.Path != "/mcp" || defaults.SecurityPolicy != nil {
		t.Errorf("empty MCPBackend projection = %+v, want /mcp and nil policy", defaults)
	}
}

func TestModelRouteProjectionPreservesOrderAndCatchAll(t *testing.T) {
	route := &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models", ResourceVersion: "9"},
		Spec: gatewayv1alpha1.ModelRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{
				{Name: "edge", SectionName: "z"},
				{Name: "edge", SectionName: "a"},
			},
			Rules: []gatewayv1alpha1.ModelRouteRule{
				{
					Name: "z-rule",
					Matches: []gatewayv1alpha1.ModelRouteMatch{
						{Headers: []gatewayv1alpha1.HTTPHeaderMatch{{
							Name:  "X-Ai-Eg-Model",
							Type:  gatewayv1alpha1.HeaderMatchExact,
							Value: " Model-Z ",
						}}},
						{},
					},
					BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "models-z", ModelNameOverride: "provider-model"}},
				},
				{Name: "a-rule", BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "models-a"}}},
			},
		},
	}
	before := route.DeepCopy()
	got := modelRouteToProjection(route)
	want := dbgen.UpsertModelRouteParams{
		Namespace: "team-a",
		Name:      "models",
		Parents: []jsonb.RouteParent{
			{Name: "edge", SectionName: "z"},
			{Name: "edge", SectionName: "a"},
		},
		Rules: []jsonb.ModelRouteRule{
			{
				Name: "z-rule",
				Matches: []jsonb.ModelRouteMatch{
					{Headers: []jsonb.ModelRouteHeaderMatch{{
						Name:  "X-Ai-Eg-Model",
						Type:  "Exact",
						Value: " Model-Z ",
					}}},
					{},
				},
				BackendRefs: []jsonb.ModelRouteBackendRef{{Name: "models-z", ModelNameOverride: "provider-model"}},
			},
			{Name: "a-rule", BackendRefs: []jsonb.ModelRouteBackendRef{{Name: "models-a"}}},
		},
		Version: "9",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("modelRouteToProjection(order, catch-all and model override) mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(before, route); diff != "" {
		t.Errorf("modelRouteToProjection() changed input (-want +got):\n%s", diff)
	}
}

func TestMCPRouteToProjectionPreservesConfig(t *testing.T) {
	createdAt := time.Date(2026, 10, 12, 9, 2, 3, 0, time.FixedZone("UTC+8", 8*60*60))
	route := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "team-a",
			Name:              "tools",
			ResourceVersion:   "9",
			CreationTimestamp: metav1.NewTime(createdAt),
		},
		Spec: gatewayv1alpha1.MCPRouteSpec{
			DisplayName: "工具路由",
			ParentRefs: []gatewayv1alpha1.ParentReference{
				{Name: "edge", SectionName: "z"},
				{Name: "edge", SectionName: "a"},
			},
			Path: ptr.To("/工具/%2F/"),
			BackendRefs: []gatewayv1alpha1.MCPBackendReference{
				{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
				{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
			},
			Authentication: &gatewayv1alpha1.MCPRouteAuthentication{
				Mode:   gatewayv1alpha1.ClientAuthModeRequired,
				Grants: []gatewayv1alpha1.MCPRouteGrant{{ConsumerName: "caller"}},
			},
		},
	}
	unchanged := route.DeepCopy()

	got := mcpRouteToProjection(route)

	want := dbgen.UpsertMCPRouteParams{
		Namespace:   "team-a",
		Name:        "tools",
		DisplayName: "工具路由",
		Version:     "9",
		CreatedAt:   createdAt.UTC(),
		Parents: []jsonb.RouteParent{
			{Name: "edge", SectionName: "z"},
			{Name: "edge", SectionName: "a"},
		},
		Path: "/工具/%2F/",
		BackendRefs: []jsonb.MCPRouteBackendRef{
			{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
			{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
		},
		Authentication: &jsonb.MCPRouteAuthentication{
			Mode:   "Required",
			Grants: []jsonb.MCPRouteGrant{{ConsumerName: "caller"}},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("mcpRouteToProjection(config) mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(unchanged, route); diff != "" {
		t.Errorf("mcpRouteToProjection changed the API object (-want +got):\n%s", diff)
	}
}

func TestMCPRouteProjectionDefaultsOmittedPath(t *testing.T) {
	route := &gatewayv1alpha1.MCPRoute{}

	got := mcpRouteToProjection(route)

	if got.Path != "/mcp" || route.Spec.Path != nil {
		t.Errorf("mcpRouteToProjection(omitted path) path = %q, input path = %v, want /mcp and nil", got.Path, route.Spec.Path)
	}
}
