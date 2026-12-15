package service

import (
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestMCPBackendDiscoverToolsRejectsDeletingService(t *testing.T) {
	client := clientfake.NewSimpleClientset(&gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "deleting", DeletionTimestamp: new(metav1.Now())},
	})
	gateway := client.GatewayV1alpha1()
	svc := NewMCPBackend(store.NewMCPBackends(gateway, nil), store.NewBackends(gateway, nil), nil)

	if _, err := svc.DiscoverTools(t.Context(), "team-a", "deleting"); !errors.Is(err, errno.ErrMCPBackendDiscoveryUnavailable) {
		t.Errorf("DiscoverTools(deleting) error = %v, want ErrMCPBackendDiscoveryUnavailable", err)
	}

	if _, err := svc.DiscoverTools(t.Context(), "team-b", "deleting"); !errors.Is(err, errorsx.ErrNotFound) || !errors.Is(err, store.ErrNotFound) {
		t.Errorf("DiscoverTools(wrong namespace) error = %v, want errorsx.ErrNotFound with store.ErrNotFound cause", err)
	}

	for _, action := range client.Actions() {
		if action.GetResource().Resource != "mcpbackends" {
			t.Errorf("unexpected backend lookup for deleting or missing service: %v", action)
		}
	}
}
