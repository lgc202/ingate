package aibackend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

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
			got := translateRepositoryError(input)
			if !errors.Is(got, tt.want) || !errors.Is(got, input) || !errors.Is(got, tt.cause) {
				t.Errorf("translateRepositoryError(%s) = %v, want %v with full cause chain", tt.name, got, tt.want)
			}
		})
	}

	if got := translateRepositoryError(nil); got != nil {
		t.Errorf("translateRepositoryError(nil) = %v, want nil", got)
	}
}

func TestPolicyStatusClassification(t *testing.T) {
	tests := []struct {
		name       string
		generation int64
		conditions []metav1.Condition
		want       string
	}{
		{
			name:       "resolved",
			generation: 3,
			conditions: []metav1.Condition{
				{Type: "Accepted", Status: metav1.ConditionTrue, ObservedGeneration: 3},
				{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 3},
			},
			want: credentialStatusResolved,
		},
		{
			name:       "conflicted",
			generation: 3,
			conditions: []metav1.Condition{
				{Type: "Accepted", Status: metav1.ConditionFalse, Reason: "Conflicted", ObservedGeneration: 3},
				{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 3},
			},
			want: credentialStatusConflicted,
		},
		{
			name:       "rejected",
			generation: 3,
			conditions: []metav1.Condition{
				{Type: "Accepted", Status: metav1.ConditionFalse, Reason: "Invalid", ObservedGeneration: 3},
			},
			want: credentialStatusRejected,
		},
		{
			name:       "invalid ref",
			generation: 3,
			conditions: []metav1.Condition{
				{Type: "Accepted", Status: metav1.ConditionTrue, ObservedGeneration: 3},
				{Type: "ResolvedRefs", Status: metav1.ConditionFalse, Reason: "SecretNotFound", ObservedGeneration: 3},
			},
			want: credentialStatusInvalidRef,
		},
		{
			name:       "stale generation falls back to pending",
			generation: 4,
			conditions: []metav1.Condition{
				{Type: "Accepted", Status: metav1.ConditionTrue, ObservedGeneration: 3},
				{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 3},
			},
			want: credentialStatusPending,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := policyStatus(repository.BackendSecurityPolicyInfo{
				Generation: tt.generation,
				Conditions: tt.conditions,
			})
			if got != tt.want {
				t.Errorf("policyStatus(%s) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}
