package v1alpha1

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestMCPBackendDefaulting(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v, want nil", err)
	}

	for _, tt := range []struct {
		name string
		path *string
		want string
	}{
		{name: "omitted", want: "/mcp"},
		{name: "explicit empty", path: ptr.To("")},
		{name: "root", path: ptr.To("/"), want: "/"},
		{name: "trailing slash", path: ptr.To("/server/mcp/"), want: "/server/mcp/"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backend := MCPBackend{Spec: MCPBackendSpec{Path: tt.path}}
			list := MCPBackendList{Items: []MCPBackend{*backend.DeepCopy()}}

			scheme.Default(&backend)
			scheme.Default(&list)

			if diff := cmp.Diff(ptr.To(tt.want), backend.Spec.Path); diff != "" {
				t.Errorf("Scheme.Default(MCPBackend).Path mismatch (-want +got):\n%s", diff)
			}

			if diff := cmp.Diff(ptr.To(tt.want), list.Items[0].Spec.Path); diff != "" {
				t.Errorf("Scheme.Default(MCPBackendList).Path mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMCPBackendConversion(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := gateway.AddToScheme(scheme); err != nil {
		t.Fatalf("gateway.AddToScheme() error = %v, want nil", err)
	}

	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v, want nil", err)
	}

	input := &MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "team-a", Generation: 3},
		Spec: MCPBackendSpec{
			DisplayName: "工具服务",
			BackendRef:  BackendReference{Name: "tool-network"},
			Path:        ptr.To("/server/mcp/"),
			SecurityPolicy: &UpstreamSecurityPolicy{
				Type: UpstreamSecurityPolicyTypeAPIKey,
				APIKey: &UpstreamAPIKeyAuth{
					SecretRef: LocalSecretReference{Name: "tools-key"},
					Header:    "X-API-Key",
					Prefix:    ptr.To(""),
				},
			},
		},
		Status: MCPBackendStatus{Conditions: []metav1.Condition{{Type: "ResolvedRefs", ObservedGeneration: 3}}},
	}

	var internal gateway.MCPBackend
	if err := scheme.Convert(input, &internal, nil); err != nil {
		t.Fatalf("Scheme.Convert(MCPBackend, internal) error = %v, want nil", err)
	}

	wantSpec := gateway.MCPBackendSpec{
		DisplayName: "工具服务",
		BackendRef:  gateway.BackendReference{Name: "tool-network"},
		Path:        ptr.To("/server/mcp/"),
		SecurityPolicy: &gateway.UpstreamSecurityPolicy{
			Type: gateway.UpstreamSecurityPolicyTypeAPIKey,
			APIKey: &gateway.UpstreamAPIKeyAuth{
				SecretRef: gateway.LocalSecretReference{Name: "tools-key"},
				Header:    "X-API-Key",
				Prefix:    ptr.To(""),
			},
		},
	}
	if diff := cmp.Diff(wantSpec, internal.Spec); diff != "" {
		t.Errorf("Scheme.Convert(MCPBackend, internal).Spec mismatch (-want +got):\n%s", diff)
	}

	var roundTrip MCPBackend
	if err := scheme.Convert(&internal, &roundTrip, nil); err != nil {
		t.Fatalf("Scheme.Convert(internal MCPBackend, external) error = %v, want nil", err)
	}

	if diff := cmp.Diff(input, &roundTrip); diff != "" {
		t.Errorf("MCPBackend conversion round trip mismatch (-want +got):\n%s", diff)
	}
}
