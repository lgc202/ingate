package gateway

import (
	"context"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestSecurityPolicyStatusPreservesOtherConditionsAndSkipsUnchangedWrites(t *testing.T) {
	fixtures := securityPolicyFixtures()
	policy := &fixtures.policies.Items[0]
	policy.Status.Conditions = []metav1.Condition{{
		Type:    "ExternalObservation",
		Status:  metav1.ConditionTrue,
		Reason:  "Observed",
		Message: "owned elsewhere",
	}}
	apiClient := newFakeClient(t, policy)
	writes := 0
	statusClient := interceptor.NewClient(apiClient, interceptor.Funcs{
		SubResourceUpdate: func(
			ctx context.Context,
			underlying client.Client,
			name string,
			object client.Object,
			options ...client.SubResourceUpdateOption,
		) error {
			writes++

			return underlying.SubResource(name).Update(ctx, object, options...)
		},
	})
	r := New(statusClient, nil)
	setTestResources(t, r, fixtures)

	if err := r.reconcileSecurityPolicies(t.Context()); err != nil {
		t.Fatalf("reconcile policy status: %v", err)
	}

	var stored gatewayv1alpha1.BackendSecurityPolicy
	if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(policy), &stored); err != nil {
		t.Fatalf("read policy status: %v", err)
	}

	accepted := meta.FindStatusCondition(stored.Status.Conditions, "Accepted")
	resolved := meta.FindStatusCondition(stored.Status.Conditions, "ResolvedRefs")
	external := meta.FindStatusCondition(stored.Status.Conditions, "ExternalObservation")
	if accepted == nil || resolved == nil || external == nil {
		t.Fatal("status update lost an owned or external condition")
	}

	if accepted.Status != metav1.ConditionTrue || resolved.Status != metav1.ConditionTrue || external.Message != "owned elsewhere" {
		t.Errorf("unexpected policy status conditions %v", stored.Status.Conditions)
	}

	if accepted.LastTransitionTime.IsZero() || resolved.LastTransitionTime.IsZero() {
		t.Error("policy condition transition time is missing")
	}

	if err := r.reconcileSecurityPolicies(t.Context()); err != nil {
		t.Fatalf("reconcile unchanged policy status: %v", err)
	}

	if writes != 1 {
		t.Errorf("policy status writes = %d, want one initial write", writes)
	}
}

func TestSecurityPolicyStatusConfirmsOnlyCompiledGeneration(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(context.Context, client.Client, *gatewayv1alpha1.BackendSecurityPolicy) error
	}{
		{
			name: "new generation",
			change: func(ctx context.Context, c client.Client, policy *gatewayv1alpha1.BackendSecurityPolicy) error {
				policy.Generation++

				return c.Update(ctx, policy)
			},
		},
		{
			name: "replacement instance",
			change: func(ctx context.Context, c client.Client, policy *gatewayv1alpha1.BackendSecurityPolicy) error {
				if err := c.Delete(ctx, policy); err != nil {
					return err
				}

				policy.UID = "replacement"
				policy.ResourceVersion = ""

				return c.Create(ctx, policy)
			},
		},
		{
			name: "deleting instance",
			change: func(ctx context.Context, c client.Client, policy *gatewayv1alpha1.BackendSecurityPolicy) error {
				policy.Finalizers = []string{"test.ingate.io/hold"}
				if err := c.Update(ctx, policy); err != nil {
					return err
				}

				return c.Delete(ctx, policy)
			},
		},
		{
			name: "deleted instance",
			change: func(ctx context.Context, c client.Client, policy *gatewayv1alpha1.BackendSecurityPolicy) error {
				return c.Delete(ctx, policy)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := securityPolicyFixtures()
			policy := fixtures.policies.Items[0].DeepCopy()
			apiClient := newFakeClient(t, policy)
			r := New(apiClient, nil)
			setTestResources(t, r, fixtures)
			if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(policy), policy); err != nil {
				t.Fatalf("read original policy: %v", err)
			}

			if err := tt.change(t.Context(), apiClient, policy); err != nil {
				t.Fatalf("prepare changed policy: %v", err)
			}

			writes := 0
			r.client = interceptor.NewClient(apiClient, interceptor.Funcs{
				SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
					writes++

					return nil
				},
			})

			if err := r.reconcileSecurityPolicies(t.Context()); err != nil {
				t.Fatalf("reconcile old policy result: %v", err)
			}

			if writes != 0 {
				t.Errorf("old policy result caused %d status writes, want none", writes)
			}
		})
	}
}

func TestSecurityPolicyStatusReturnsClientFailures(t *testing.T) {
	for _, operation := range []string{"get", "update"} {
		t.Run(operation, func(t *testing.T) {
			fixtures := securityPolicyFixtures()
			apiClient := newFakeClient(t, &fixtures.policies.Items[0])
			r := New(apiClient, nil)
			setTestResources(t, r, fixtures)
			cause := errors.New("status operation unavailable")
			hooks := interceptor.Funcs{}
			if operation == "get" {
				hooks.Get = func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return cause
				}
			} else {
				hooks.SubResourceUpdate = func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
					return cause
				}
			}

			r.client = interceptor.NewClient(apiClient, hooks)

			if err := r.reconcileSecurityPolicies(t.Context()); !errors.Is(err, cause) {
				t.Errorf("policy status %s error = %v, want original cause", operation, err)
			}
		})
	}
}

func TestReconcileUpdatesPolicyStatusWhenPublicationFails(t *testing.T) {
	fixtures := securityPolicyFixtures()
	policy := &fixtures.policies.Items[0]
	apiClient := newFakeClient(t, policy)
	cause := errors.New("data plane publication unavailable")
	r := New(apiClient, publisherFunc(func(context.Context, dataplane.Config) error { return cause }))
	setTestResources(t, r, fixtures)

	_, err := r.Reconcile(t.Context(), sharedRequest())

	if !errors.Is(err, cause) {
		t.Errorf("Reconcile error = %v, want original publication cause", err)
	}

	var stored gatewayv1alpha1.BackendSecurityPolicy
	if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(policy), &stored); err != nil {
		t.Fatalf("read reconciled policy: %v", err)
	}

	assertAcceptedCondition(t, stored.Status.Conditions, metav1.ConditionTrue, "Accepted", 1)
}
