package mcproute

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestServiceWritesOrderedBackendRefs(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	api := client.GatewayV1alpha1()
	service := New(repository.NewMCPRoute(api, nil))
	parents := []gatewayv1alpha1.ParentReference{{Name: "edge"}}
	refs := []gatewayv1alpha1.MCPBackendReference{
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
	}

	created, err := service.Create(t.Context(), CreateParams{Namespace: "team-a", ParentRefs: parents, BackendRefs: refs})
	if err != nil {
		t.Fatalf("Create(aggregate) error = %v, want nil", err)
	}

	if diff := cmp.Diff(refs, created.BackendRefs); diff != "" {
		t.Errorf("Create(aggregate) backend refs mismatch (-want +got):\n%s", diff)
	}

	next := []gatewayv1alpha1.MCPBackendReference{
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"read"}},
		{Name: "mcp-search", ToolPrefix: "lookup"},
	}
	updated, err := service.Update(t.Context(), UpdateParams{
		Namespace: "team-a", Name: created.Name, Version: created.Version, ParentRefs: parents, BackendRefs: next,
	})
	if err != nil {
		t.Fatalf("Update(aggregate) error = %v, want nil", err)
	}

	if diff := cmp.Diff(next, updated.BackendRefs); diff != "" {
		t.Errorf("Update(aggregate) backend refs mismatch (-want +got):\n%s", diff)
	}

	stored, err := api.MCPRoutes("team-a").Get(t.Context(), created.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("API Get(updated route) error = %v, want nil", err)
	}

	if diff := cmp.Diff(next, stored.Spec.BackendRefs); diff != "" {
		t.Errorf("API Get(updated route) backend refs mismatch (-want +got):\n%s", diff)
	}
}

func TestTranslateRepositoryErrorPreservesCause(t *testing.T) {
	for _, tt := range []struct {
		name  string
		cause error
		want  error
	}{
		{name: "invalid", cause: repository.ErrInvalid, want: ErrInvalidArgument},
		{name: "identity conflict", cause: repository.ErrAlreadyExists, want: ErrAlreadyExists},
		{name: "not found", cause: repository.ErrNotFound, want: ErrNotFound},
		{name: "version conflict", cause: repository.ErrConflict, want: ErrConflict},
		{name: "canceled", cause: context.Canceled, want: context.Canceled},
		{name: "deadline", cause: context.DeadlineExceeded, want: context.DeadlineExceeded},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := fmt.Errorf("storage context: %w", tt.cause)
			got := repositoryErrors.Translate(input)
			if !errors.Is(got, tt.want) || !errors.Is(got, input) || !errors.Is(got, tt.cause) {
				t.Errorf("repositoryErrors.Translate(%s) = %v, want %v with full cause chain", tt.name, got, tt.want)
			}
		})
	}

	if got := repositoryErrors.Translate(nil); got != nil {
		t.Errorf("repositoryErrors.Translate(nil) = %v, want nil", got)
	}
}
