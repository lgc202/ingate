package store

import (
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestTranslateK8sError(t *testing.T) {
	resource := schema.GroupResource{Group: "gateway.ingate.io", Resource: "httproutes"}
	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "invalid", err: apierrors.NewBadRequest("invalid page token"), want: errno.ErrInvalid},
		{name: "already exists", err: apierrors.NewAlreadyExists(resource, "public"), want: errno.ErrAlreadyExists},
		{name: "not found", err: apierrors.NewNotFound(resource, "public"), want: errno.ErrNotFound},
		{name: "conflict", err: apierrors.NewConflict(resource, "public", errors.New("stale version")), want: errno.ErrConflict},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := translateK8sError(tt.err); !errors.Is(err, tt.want) {
				t.Errorf("translateK8sError(%v) = %v, want %v", tt.err, err, tt.want)
			}
		})
	}
}

func TestGatewayUpdatePopulatesMetadataAndChecksVersionConflict(t *testing.T) {
	now := metav1.Now()
	client := clientfake.NewSimpleClientset()
	_, err := client.GatewayV1alpha1().Gateways("team-a").Create(t.Context(), &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "team-a",
			Name:              "edge",
			UID:               k8stypes.UID("uid-1"),
			ResourceVersion:   "v1",
			CreationTimestamp: now,
			DeletionTimestamp: &now,
		},
		Spec: gatewayv1alpha1.GatewaySpec{DisplayName: "Old"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("seed gateway: %v", err)
	}

	gateways := NewGateways(client.GatewayV1alpha1(), nil)
	if _, err := gateways.Update(t.Context(), "team-a", "edge", "stale", gatewayv1alpha1.GatewaySpec{DisplayName: "New"}); !errors.Is(err, errno.ErrConflict) {
		t.Fatalf("Update(stale version) error = %v, want errno.ErrConflict", err)
	}

	updated, err := gateways.Update(t.Context(), "team-a", "edge", "v1", gatewayv1alpha1.GatewaySpec{DisplayName: "New"})
	if err != nil {
		t.Fatalf("Update(matching version) error = %v, want nil", err)
	}

	if updated.UID != "uid-1" || !updated.Terminating || updated.Spec.DisplayName != "New" {
		t.Errorf("Update() = %+v, want UID=uid-1, Terminating=true, DisplayName=New", updated)
	}
}
