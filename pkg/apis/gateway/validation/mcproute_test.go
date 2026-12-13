package validation

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateMCPRoute(t *testing.T) {
	for _, tt := range []struct {
		name      string
		mutate    func(*gateway.MCPRoute)
		wantField string
		wantType  field.ErrorType
	}{
		{name: "unresolved references", mutate: func(*gateway.MCPRoute) {}},
		{
			name:      "missing namespace",
			mutate:    func(r *gateway.MCPRoute) { r.Namespace = "" },
			wantField: "metadata.namespace",
			wantType:  field.ErrorTypeRequired,
		},
		{
			name:      "invalid namespace",
			mutate:    func(r *gateway.MCPRoute) { r.Namespace = "Team.A" },
			wantField: "metadata.namespace",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "no parent",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.ParentRefs = nil },
			wantField: "spec.parentRefs",
			wantType:  field.ErrorTypeRequired,
		},
		{
			name:      "invalid parent",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.ParentRefs[0].Name = "Invalid" },
			wantField: "spec.parentRefs[0].name",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "invalid section",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.ParentRefs[0].SectionName = "Invalid" },
			wantField: "spec.parentRefs[0].sectionName",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "duplicate parent",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.ParentRefs = append(r.Spec.ParentRefs, r.Spec.ParentRefs[0]) },
			wantField: "spec.parentRefs[1]",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name: "whole gateway and section overlap",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.ParentRefs = append(r.Spec.ParentRefs, gateway.ParentReference{Name: "missing-gateway", SectionName: "http"})
			},
			wantField: "spec.parentRefs[1]",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "empty MCPBackend name",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.BackendRefs[0].Name = "" },
			wantField: "spec.backendRefs[0].name",
			wantType:  field.ErrorTypeRequired,
		},
		{
			name:      "invalid MCPBackend name",
			mutate:    func(r *gateway.MCPRoute) { r.Spec.BackendRefs[0].Name = "Invalid" },
			wantField: "spec.backendRefs[0].name",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name: "duplicate consumer grant",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.Authentication = &gateway.MCPRouteAuthentication{
					Mode:   gateway.ClientAuthModeRequired,
					Grants: []gateway.MCPRouteGrant{{ConsumerName: "caller"}, {ConsumerName: "caller"}},
				}
			},
			wantField: "spec.authentication.grants[1].consumerName",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name: "duplicate tool name",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.Authentication = &gateway.MCPRouteAuthentication{
					Mode:   gateway.ClientAuthModeRequired,
					Grants: []gateway.MCPRouteGrant{{ConsumerName: "caller", Tools: []string{"search", "search"}}},
				}
			},
			wantField: "spec.authentication.grants[0].tools[1]",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name: "empty auth mode without grants",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.Authentication = &gateway.MCPRouteAuthentication{}
			},
		},
		{
			name: "empty auth mode with grants requires mode",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.Authentication = &gateway.MCPRouteAuthentication{
					Grants: []gateway.MCPRouteGrant{{ConsumerName: "caller"}},
				}
			},
			wantField: "spec.authentication.mode",
			wantType:  field.ErrorTypeRequired,
		},
		{
			name: "none auth mode forbids grants",
			mutate: func(r *gateway.MCPRoute) {
				r.Spec.Authentication = &gateway.MCPRouteAuthentication{
					Mode:   gateway.ClientAuthModeNone,
					Grants: []gateway.MCPRouteGrant{{ConsumerName: "caller"}},
				}
			},
			wantField: "spec.authentication.grants",
			wantType:  field.ErrorTypeForbidden,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := validMCPRoute()
			tt.mutate(route)
			before := route.DeepCopy()

			errs := ValidateMCPRoute(route)

			if diff := cmp.Diff(before, route); diff != "" {
				t.Errorf("ValidateMCPRoute(%s) changed input (-want +got):\n%s", tt.name, diff)
			}

			if tt.wantField == "" && len(errs) != 0 {
				t.Errorf("ValidateMCPRoute(%s) = %v, want no errors", tt.name, errs)
			}

			if tt.wantField != "" && (len(errs) != 1 || errs[0].Field != tt.wantField || errs[0].Type != tt.wantType) {
				t.Errorf("ValidateMCPRoute(%s) = %v, want one %s error at %s", tt.name, errs, tt.wantType, tt.wantField)
			}
		})
	}
}

func TestValidateMCPRouteBackendRefs(t *testing.T) {
	refs := make([]gateway.MCPBackendReference, 17)
	for i := range refs {
		name := fmt.Sprintf("backend-%d", i)
		refs[i] = gateway.MCPBackendReference{Name: name, ToolPrefix: name}
	}

	tools := make([]string, 129)
	for i := range tools {
		tools[i] = fmt.Sprintf("tool-%d", i)
	}

	maxPrefix := strings.Repeat("a", 32)
	for _, tt := range []struct {
		name      string
		refs      []gateway.MCPBackendReference
		wantField string
		wantType  field.ErrorType
	}{
		{name: "single backend", refs: []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "one"}}},
		{name: "single backend with tools", refs: []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "one", Tools: tools[:128]}}},
		{
			name: "single backend with prefix and tools at exposed name limit",
			refs: []gateway.MCPBackendReference{{Name: "one", ToolPrefix: maxPrefix, Tools: []string{strings.Repeat("a", 94)}}},
		},
		{
			name: "same upstream tool on distinct backends",
			refs: []gateway.MCPBackendReference{
				{Name: "one.example", ToolPrefix: "a", Tools: []string{"Search__issue"}},
				{Name: "two", ToolPrefix: "b-2", Tools: []string{"Search__issue"}},
			},
		},
		{
			name:      "missing prefix on single backend",
			refs:      []gateway.MCPBackendReference{{Name: "one"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeRequired,
		},
		{name: "maximum backends", refs: refs[:16]},
		{name: "no backend", wantField: "spec.backendRefs", wantType: field.ErrorTypeRequired},
		{name: "too many backends", refs: refs, wantField: "spec.backendRefs", wantType: field.ErrorTypeTooMany},
		{
			name: "duplicate backend name",
			refs: []gateway.MCPBackendReference{
				{Name: "one", ToolPrefix: "a"}, {Name: "one", ToolPrefix: "b"},
			},
			wantField: "spec.backendRefs[1].name",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name: "duplicate prefix",
			refs: []gateway.MCPBackendReference{
				{Name: "one", ToolPrefix: "a"}, {Name: "two", ToolPrefix: "a"},
			},
			wantField: "spec.backendRefs[1].toolPrefix",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name: "missing prefix on one of multiple backends",
			refs: []gateway.MCPBackendReference{
				{Name: "one", ToolPrefix: "a"}, {Name: "two"},
			},
			wantField: "spec.backendRefs[1].toolPrefix",
			wantType:  field.ErrorTypeRequired,
		},
		{
			name:      "underscore in prefix",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "a_b"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "dot in prefix",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "a.b"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "uppercase in prefix",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "Ab"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "hyphen at end of prefix",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "a-"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "prefix longer than 32 characters",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: maxPrefix + "a"}},
			wantField: "spec.backendRefs[0].toolPrefix",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "duplicate tool name",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "one", Tools: []string{"search", "search"}}},
			wantField: "spec.backendRefs[0].tools[1]",
			wantType:  field.ErrorTypeDuplicate,
		},
		{
			name:      "invalid tool name",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "one", Tools: []string{"search issues"}}},
			wantField: "spec.backendRefs[0].tools[0]",
			wantType:  field.ErrorTypeInvalid,
		},
		{
			name:      "too many tools",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: "one", Tools: tools}},
			wantField: "spec.backendRefs[0].tools",
			wantType:  field.ErrorTypeTooMany,
		},
		{
			name:      "exposed tool name longer than 128 characters",
			refs:      []gateway.MCPBackendReference{{Name: "one", ToolPrefix: maxPrefix, Tools: []string{strings.Repeat("a", 95)}}},
			wantField: "spec.backendRefs[0].tools[0]",
			wantType:  field.ErrorTypeInvalid,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := validMCPRoute()
			route.Spec.BackendRefs = tt.refs

			errs := ValidateMCPRoute(route)

			if tt.wantField == "" {
				if len(errs) != 0 {
					t.Errorf("ValidateMCPRoute() = %v, want no errors", errs)
				}

				return
			}

			if len(errs) != 1 || errs[0].Field != tt.wantField || errs[0].Type != tt.wantType {
				t.Errorf("ValidateMCPRoute() = %v, want one %s error at %s", errs, tt.wantType, tt.wantField)
			}
		})
	}
}

func TestValidateMCPPaths(t *testing.T) {
	for _, tt := range []struct {
		name     string
		value    *string
		wantType field.ErrorType
	}{
		{name: "omitted"},
		{name: "empty", value: ptr.To(""), wantType: field.ErrorTypeRequired},
		{name: "root", value: ptr.To("/")},
		{name: "trailing slash", value: ptr.To("/tools/mcp/")},
		{name: "encoded path", value: ptr.To("/tools/%E5%B7%A5%E5%85%B7")},
		{name: "internal double slash", value: ptr.To("/tools//mcp"), wantType: field.ErrorTypeInvalid},
		{name: "dot segment", value: ptr.To("/tools/../mcp")},
		{name: "maximum ASCII length", value: ptr.To("/" + strings.Repeat("a", 1023))},
		{name: "excess ASCII length", value: ptr.To("/" + strings.Repeat("a", 1024)), wantType: field.ErrorTypeTooLong},
		{name: "maximum Unicode length", value: ptr.To("/" + strings.Repeat("工", 1023))},
		{name: "excess Unicode length", value: ptr.To("/" + strings.Repeat("工", 1024)), wantType: field.ErrorTypeTooLong},
		{name: "relative", value: ptr.To("mcp"), wantType: field.ErrorTypeInvalid},
		{name: "URL", value: ptr.To("https://example.com/mcp"), wantType: field.ErrorTypeInvalid},
		{name: "authority", value: ptr.To("//example.com/mcp"), wantType: field.ErrorTypeInvalid},
		{name: "query", value: ptr.To("/mcp?token=x"), wantType: field.ErrorTypeInvalid},
		{name: "empty query", value: ptr.To("/mcp?"), wantType: field.ErrorTypeInvalid},
		{name: "fragment", value: ptr.To("/mcp#part"), wantType: field.ErrorTypeInvalid},
		{name: "empty fragment", value: ptr.To("/mcp#"), wantType: field.ErrorTypeInvalid},
		{name: "invalid escape", value: ptr.To("/mcp%ZZ"), wantType: field.ErrorTypeInvalid},
		{name: "control character", value: ptr.To("/mcp\n"), wantType: field.ErrorTypeInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := validMCPRoute()
			route.Spec.Path = tt.value
			backend := validMCPBackend()
			backend.Spec.Path = tt.value

			for resource, errs := range map[string]field.ErrorList{
				"MCPRoute":   ValidateMCPRoute(route),
				"MCPBackend": ValidateMCPBackend(backend),
			} {
				if tt.wantType == "" && len(errs) != 0 {
					t.Errorf("Validate%s(%s) = %v, want no errors", resource, tt.name, errs)
				}

				if tt.wantType != "" && (len(errs) != 1 || errs[0].Field != "spec.path" || errs[0].Type != tt.wantType) {
					t.Errorf("Validate%s(%s) = %v, want one %s error at spec.path", resource, tt.name, errs, tt.wantType)
				}
			}
		})
	}
}

func TestMCPRouteParentLimit(t *testing.T) {
	route := validMCPRoute()
	route.Spec.ParentRefs = nil
	for i := range 16 {
		route.Spec.ParentRefs = append(route.Spec.ParentRefs, gateway.ParentReference{Name: fmt.Sprintf("gateway-%d", i)})
	}

	if errs := ValidateMCPRoute(route); len(errs) != 0 {
		t.Errorf("ValidateMCPRoute(16 parents) = %v, want no errors", errs)
	}

	route.Spec.ParentRefs = append(route.Spec.ParentRefs, gateway.ParentReference{Name: "gateway-16"})
	errs := ValidateMCPRoute(route)
	if len(errs) != 1 || errs[0].Field != "spec.parentRefs" || errs[0].Type != field.ErrorTypeTooMany {
		t.Errorf("ValidateMCPRoute(17 parents) = %v, want one TooMany error at spec.parentRefs", errs)
	}
}

func TestValidateMCPRouteUpdate(t *testing.T) {
	previous := validMCPRoute()
	previous.ResourceVersion = "1"
	next := previous.DeepCopy()
	next.Spec.DisplayName = "更新展示名称"
	next.Spec.Path = ptr.To("/tools/mcp/")
	if errs := ValidateMCPRouteUpdate(next, previous); len(errs) != 0 {
		t.Errorf("ValidateMCPRouteUpdate(changed spec) = %v, want no errors", errs)
	}

	next.Name = "renamed"
	errs := ValidateMCPRouteUpdate(next, previous)
	if len(errs) != 1 || errs[0].Field != "metadata.name" || errs[0].Type != field.ErrorTypeInvalid {
		t.Errorf("ValidateMCPRouteUpdate(renamed) = %v, want one Invalid error at metadata.name", errs)
	}
}

func TestMCPRouteStatusRejectsDuplicateParents(t *testing.T) {
	previous := validMCPRoute()
	previous.ResourceVersion = "1"
	next := previous.DeepCopy()
	parent := gateway.RouteParentStatus{
		ParentRef:      gateway.ParentReference{Name: "missing-gateway"},
		ControllerName: "gateway.ingate.io/test",
	}
	next.Status.Parents = []gateway.RouteParentStatus{parent, parent}
	errs := ValidateMCPRouteStatusUpdate(next, previous)
	if len(errs) != 1 || errs[0].Field != "status.parents[1]" || errs[0].Type != field.ErrorTypeDuplicate {
		t.Errorf("ValidateMCPRouteStatusUpdate(duplicate parents) = %v, want one Duplicate error at status.parents[1]", errs)
	}
}

func TestValidateMCPRouteDoesNotReportDuplicateForEmptyEntries(t *testing.T) {
	route := validMCPRoute()
	route.Spec.BackendRefs = []gateway.MCPBackendReference{
		{Name: "", ToolPrefix: "a"},
		{Name: "", ToolPrefix: "b"},
	}
	route.Spec.Authentication = &gateway.MCPRouteAuthentication{
		Mode: gateway.ClientAuthModeRequired,
		Grants: []gateway.MCPRouteGrant{
			{ConsumerName: "", Tools: []string{"", ""}},
			{ConsumerName: ""},
		},
	}

	errs := ValidateMCPRoute(route)
	for _, err := range errs {
		if err.Type == field.ErrorTypeDuplicate {
			t.Errorf("ValidateMCPRoute(empty entries) emitted spurious duplicate error: %v", err)
		}
	}

	if len(errs) != 6 {
		t.Errorf("ValidateMCPRoute(empty entries) error count = %d (%v), want 6 (2 backend names, 2 consumer names, 2 tool names)", len(errs), errs)
	}
}

func validMCPRoute() *gateway.MCPRoute {
	return &gateway.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
		Spec: gateway.MCPRouteSpec{
			DisplayName: "工具入口",
			ParentRefs:  []gateway.ParentReference{{Name: "missing-gateway"}},
			BackendRefs: []gateway.MCPBackendReference{{Name: "missing-backend", ToolPrefix: "tools"}},
		},
	}
}
