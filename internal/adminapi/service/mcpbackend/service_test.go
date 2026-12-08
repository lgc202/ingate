package mcpbackend

import (
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestDiscoverToolsRequiresUsableServiceReference(t *testing.T) {
	client := clientfake.NewSimpleClientset(&gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "unconfigured"},
	})
	gateway := client.GatewayV1alpha1()
	svc := New(repository.NewMCPBackend(gateway, nil), repository.NewBackend(gateway, nil), nil)

	if _, err := svc.DiscoverTools(t.Context(), "team-a", "unconfigured"); !errors.Is(err, ErrDiscoveryUnavailable) {
		t.Errorf("DiscoverTools(unconfigured) error = %v, want ErrDiscoveryUnavailable", err)
	}

	if _, err := svc.DiscoverTools(t.Context(), "team-b", "unconfigured"); !errors.Is(err, ErrNotFound) {
		t.Errorf("DiscoverTools(wrong namespace) error = %v, want ErrNotFound", err)
	}

	for _, action := range client.Actions() {
		if action.GetResource().Resource != "mcpbackends" {
			t.Errorf("unexpected lookup without service reference: %v", action)
		}
	}
}
