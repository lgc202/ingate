package gateway

import (
	"reflect"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestSecurityPolicyResolution(t *testing.T) {
	for _, tt := range []struct {
		name           string
		change         func(*resourceFixtures)
		acceptedReason string
		resolvedReason string
	}{
		{name: "valid references", acceptedReason: "Accepted", resolvedReason: "ResolvedRefs"},
		{
			name: "missing target",
			change: func(f *resourceFixtures) {
				f.aiBackends.Items = nil
			},
			acceptedReason: "TargetNotFound", resolvedReason: "BackendNotFound",
		},
		{
			name: "target in another namespace",
			change: func(f *resourceFixtures) {
				f.aiBackends.Items[0].Namespace = "team-b"
			},
			acceptedReason: "TargetNotFound", resolvedReason: "BackendNotFound",
		},
		{
			name: "deleting target",
			change: func(f *resourceFixtures) {
				f.aiBackends.Items[0].DeletionTimestamp = new(metav1.Now())
			},
			acceptedReason: "TargetNotFound", resolvedReason: "BackendNotFound",
		},
		{
			name: "missing secret",
			change: func(f *resourceFixtures) {
				f.secrets.Items = nil
			},
			acceptedReason: "Accepted", resolvedReason: "SecretNotFound",
		},
		{
			name: "secret in another namespace",
			change: func(f *resourceFixtures) {
				f.secrets.Items[0].Namespace = "team-b"
			},
			acceptedReason: "Accepted", resolvedReason: "SecretNotFound",
		},
		{
			name: "invalid secret",
			change: func(f *resourceFixtures) {
				f.secrets.Items[0].Data["apiKey"] = []byte("key\r\nheader: injected")
			},
			acceptedReason: "Accepted", resolvedReason: "InvalidSecret",
		},
		{
			name: "conflicting policies",
			change: func(f *resourceFixtures) {
				other := *f.policies.Items[0].DeepCopy()
				other.Name = "other"
				f.policies.Items = append(f.policies.Items, other)
			},
			acceptedReason: "Conflicted", resolvedReason: "ResolvedRefs",
		},
		{
			name: "invalid competing policy still conflicts",
			change: func(f *resourceFixtures) {
				other := *f.policies.Items[0].DeepCopy()
				other.Name = "other"
				other.Spec.APIKey.SecretRef.Name = "absent"
				f.policies.Items = append(f.policies.Items, other)
			},
			acceptedReason: "Conflicted", resolvedReason: "ResolvedRefs",
		},
		{
			name: "same target name in another namespace",
			change: func(f *resourceFixtures) {
				other := *f.policies.Items[0].DeepCopy()
				other.Name = "other"
				other.Namespace = "team-b"
				f.policies.Items = append(f.policies.Items, other)
			},
			acceptedReason: "Accepted", resolvedReason: "ResolvedRefs",
		},
		{
			name: "deleting competing policy",
			change: func(f *resourceFixtures) {
				other := *f.policies.Items[0].DeepCopy()
				other.Name = "other"
				other.DeletionTimestamp = new(metav1.Now())
				f.policies.Items = append(f.policies.Items, other)
			},
			acceptedReason: "Accepted", resolvedReason: "ResolvedRefs",
		},
		{
			name: "one missing target in multiple references",
			change: func(f *resourceFixtures) {
				ref := f.policies.Items[0].Spec.TargetRefs[0]
				ref.Name = "absent"
				f.policies.Items[0].Spec.TargetRefs = append(f.policies.Items[0].Spec.TargetRefs, ref)
			},
			acceptedReason: "TargetNotFound", resolvedReason: "BackendNotFound",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixtures := securityPolicyFixtures()
				if tt.change != nil {
					tt.change(&fixtures)
				}

				s, _ := newCompilationTestSource(t, fixtures)
				startCompilationTestSource(t, s)
				synctest.Wait()

				assertPolicyResolution(t, s, "team-a/auth", tt.acceptedReason, tt.resolvedReason)
			})
		})
	}
}

func TestSecurityPolicyDependenciesRecoverAndStayScoped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := securityPolicyFixtures()
		target := fixtures.aiBackends.Items[0].DeepCopy()
		secret := fixtures.secrets.Items[0].DeepCopy()
		other := *fixtures.policies.Items[0].DeepCopy()
		other.Name = "unrelated"
		other.Spec.TargetRefs[0].Name = "unrelated"
		other.Spec.APIKey.SecretRef.Name = "unrelated"
		fixtures.policies.Items = append(fixtures.policies.Items, other)
		fixtures.aiBackends.Items = nil
		fixtures.secrets.Items = nil
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		unrelated := *s.policyStatuses.GetKey("team-a/unrelated")
		assertPolicyResolution(t, s, "team-a/auth", "TargetNotFound", "BackendNotFound")

		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Add(target)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "SecretNotFound")

		producers[reflect.TypeFor[*corev1.Secret]()].Add(secret)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "ResolvedRefs")

		conflicting := fixtures.policies.Items[0].DeepCopy()
		conflicting.Name = "conflicting"
		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Add(conflicting)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Conflicted", "ResolvedRefs")
		assertPolicyResolution(t, s, "team-a/conflicting", "Conflicted", "ResolvedRefs")

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Delete(conflicting)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "ResolvedRefs")
		if s.policyStatuses.GetKey("team-a/conflicting") != nil {
			t.Error("deleted policy remains in status collection")
		}

		producers[reflect.TypeFor[*corev1.Secret]()].Delete(secret)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "SecretNotFound")

		secret.UID = "replacement"
		producers[reflect.TypeFor[*corev1.Secret]()].Add(secret)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "ResolvedRefs")
		if got := *s.policyStatuses.GetKey("team-a/unrelated"); got != unrelated {
			t.Error("unrelated policy status was rebuilt")
		}
	})
}

func TestSecurityPolicyProjectionIgnoresStatusAndMetadata(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := securityPolicyFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		previous := *s.policyStatuses.GetKey("team-a/auth")
		policy := fixtures.policies.Items[0].DeepCopy()
		policy.Labels = map[string]string{"display": "new"}
		policy.Status.Conditions = []metav1.Condition{{Type: "Accepted", Status: metav1.ConditionTrue}}
		secret := fixtures.secrets.Items[0].DeepCopy()
		secret.Data["unrelated"] = []byte("unused")
		secret.Data["apiKey"] = []byte("another-valid-key")

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Modify(policy)
		producers[reflect.TypeFor[*corev1.Secret]()].Modify(secret)
		synctest.Wait()

		if got := *s.policyStatuses.GetKey("team-a/auth"); got != previous {
			t.Error("status-only and valid-to-valid secret changes rebuilt policy status")
		}

		secret.Data["apiKey"] = []byte("invalid key")
		producers[reflect.TypeFor[*corev1.Secret]()].Modify(secret)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "InvalidSecret")
	})
}

func TestSecurityPolicyFollowsChangedReferences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := securityPolicyFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		policy := fixtures.policies.Items[0].DeepCopy()
		policy.Spec.APIKey.SecretRef.Name = "replacement-key"

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Modify(policy)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "SecretNotFound")

		secret := fixtures.secrets.Items[0].DeepCopy()
		secret.Name = "replacement-key"
		producers[reflect.TypeFor[*corev1.Secret]()].Add(secret)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "ResolvedRefs")
		previous := *s.policyStatuses.GetKey("team-a/auth")

		oldSecret := fixtures.secrets.Items[0].DeepCopy()
		oldSecret.Data["apiKey"] = []byte("invalid old key")
		producers[reflect.TypeFor[*corev1.Secret]()].Modify(oldSecret)
		synctest.Wait()

		if got := *s.policyStatuses.GetKey("team-a/auth"); got != previous {
			t.Error("old Secret changed the status after the reference moved")
		}

		target := fixtures.aiBackends.Items[0].DeepCopy()
		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Delete(target)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "TargetNotFound", "BackendNotFound")

		target.UID = "replacement-target"
		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Add(target)
		synctest.Wait()

		assertPolicyResolution(t, s, "team-a/auth", "Accepted", "ResolvedRefs")
	})
}

func TestCredentialSecretValidation(t *testing.T) {
	for _, tt := range []struct {
		name     string
		key      string
		typeName corev1.SecretType
		deleting bool
		valid    bool
	}{
		{name: "provider key", key: "sk-example", typeName: corev1.SecretTypeOpaque, valid: true},
		{name: "Bearer alphabet", key: "AZaz09-._~+/==", typeName: corev1.SecretTypeOpaque, valid: true},
		{name: "empty key", typeName: corev1.SecretTypeOpaque},
		{name: "padding only", key: "==", typeName: corev1.SecretTypeOpaque},
		{name: "interior padding", key: "key=rest", typeName: corev1.SecretTypeOpaque},
		{name: "leading space", key: " key", typeName: corev1.SecretTypeOpaque},
		{name: "embedded space", key: "a b", typeName: corev1.SecretTypeOpaque},
		{name: "trailing newline", key: "key\n", typeName: corev1.SecretTypeOpaque},
		{name: "header injection", key: "key\r\nX-Injected: yes", typeName: corev1.SecretTypeOpaque},
		{name: "non ASCII", key: "密钥", typeName: corev1.SecretTypeOpaque},
		{name: "other type", key: "key", typeName: corev1.SecretTypeTLS},
		{name: "deleting", key: "key", typeName: corev1.SecretTypeOpaque, deleting: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider-key"},
				Type:       tt.typeName,
				Data:       map[string][]byte{"apiKey": []byte(tt.key)},
			}
			if tt.deleting {
				secret.DeletionTimestamp = new(metav1.Now())
			}

			compiled := compileCredentialSecret(secret)

			if compiled.valid != tt.valid || compiled.ResourceName() != "team-a/provider-key" {
				t.Errorf("credential validity/name = %t/%q, want %t/team-a/provider-key", compiled.valid, compiled.ResourceName(), tt.valid)
			}
		})
	}
}

func assertPolicyResolution(t *testing.T, s *compilationSource, name, acceptedReason, resolvedReason string) {
	t.Helper()
	status := s.policyStatuses.GetKey(name)
	if status == nil {
		t.Fatalf("policy %q has no status result", name)
	}

	for conditionType, reason := range map[string]string{"Accepted": acceptedReason, "ResolvedRefs": resolvedReason} {
		condition := meta.FindStatusCondition((*status).conditions, conditionType)
		if condition == nil {
			t.Fatalf("policy %q has no %s condition", name, conditionType)
		}

		want := metav1.ConditionFalse
		if reason == "Accepted" || reason == "ResolvedRefs" {
			want = metav1.ConditionTrue
		}

		if condition.Status != want || condition.Reason != reason || condition.ObservedGeneration != 1 {
			t.Errorf("policy %q %s = %+v, want %s/%s at generation 1", name, conditionType, condition, want, reason)
		}
	}
}

func securityPolicyFixtures() resourceFixtures {
	return resourceFixtures{
		policies: gatewayv1alpha1.BackendSecurityPolicyList{Items: []gatewayv1alpha1.BackendSecurityPolicy{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "auth", UID: "original-policy", Generation: 1},
			Spec: gatewayv1alpha1.BackendSecurityPolicySpec{
				TargetRefs: []gatewayv1alpha1.LocalPolicyTargetReference{{Group: gatewayv1alpha1.GroupName, Kind: "AIBackend", Name: "provider"}},
				Type:       gatewayv1alpha1.BackendSecurityPolicyTypeAPIKey,
				APIKey:     &gatewayv1alpha1.BackendSecurityPolicyAPIKey{SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "provider-key"}},
			},
		}}},
		aiBackends: gatewayv1alpha1.AIBackendList{Items: []gatewayv1alpha1.AIBackend{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider"},
			Spec: gatewayv1alpha1.AIBackendSpec{
				BackendRef: gatewayv1alpha1.BackendReference{Name: "provider-network"},
				Schema:     gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI},
			},
		}}},
		secrets: corev1.SecretList{Items: []corev1.Secret{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider-key"},
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{"apiKey": []byte("sk-example")},
		}}},
	}
}
