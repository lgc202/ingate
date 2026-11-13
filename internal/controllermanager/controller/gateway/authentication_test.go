package gateway

import (
	"errors"
	"reflect"
	"testing"
	"testing/synctest"

	"istio.io/istio/pkg/kube/krt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestAuthenticationTranslationRotatesOneResource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		entry := *s.tables.GetKey("gateway/team-a/public/listener/api")
		const authentication = "authentication/team-a/provider-key"
		if before.sources[authentication].resource.GetAuthentication().GetApiKey() != "sk-example" {
			t.Fatal("initial credential resource is missing")
		}

		for _, source := range before.sources {
			if rule := source.resource.GetModelRule(); rule != nil && rule.GetTarget().GetAuthenticationRef() != authentication {
				t.Error("model rule does not reference the independent credential")
			}
		}

		secret := fixtures.secrets.Items[0].DeepCopy()
		secret.Data["apiKey"] = []byte("sk-rotated")
		producers[reflect.TypeFor[*corev1.Secret]()].Modify(secret)
		synctest.Wait()

		after := compileTestAITranslation(t, before, s.readPublication())
		for name, previous := range before.sources {
			if changed := previous.resource != after.sources[name].resource; changed != (name == authentication) {
				t.Errorf("credential rotation changed resource %q = %t", name, changed)
			}
		}

		if *s.tables.GetKey("gateway/team-a/public/listener/api") != entry {
			t.Error("credential rotation recompiled the entry table")
		}

		if before.sources[authentication].resource.GetAuthentication().GetApiKey() != "sk-example" {
			t.Error("credential rotation mutated the previous resource")
		}

		producers[reflect.TypeFor[*corev1.Secret]()].Delete(secret)
		synctest.Wait()

		removed := compileTestAITranslation(t, after, s.readPublication())
		if _, exists := removed.sources[authentication]; exists {
			t.Error("removed Secret still has an authentication resource")
		}

		for name, previous := range after.sources {
			if name != authentication && removed.sources[name].resource != previous.resource {
				t.Errorf("Secret deletion changed rule or entry %q instead of preserving its credential reference", name)
			}
		}
	})
}

func TestAuthenticationConflictRejectsAndPolicyRemovalEnablesAnonymous(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		conflict := fixtures.policies.Items[0].DeepCopy()
		conflict.Name = "competing"

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Add(conflict)
		synctest.Wait()

		conflicted := compileTestAITranslation(t, before, s.readPublication())
		for _, source := range conflicted.sources {
			if rule := source.resource.GetModelRule(); rule != nil && rule.GetUnavailable() == nil {
				t.Error("conflicting policies did not preserve the rule as unavailable")
			}
		}

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Delete(conflict)
		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Delete(fixtures.policies.Items[0].DeepCopy())
		synctest.Wait()

		anonymous := compileTestAITranslation(t, conflicted, s.readPublication())
		for _, source := range anonymous.sources {
			if source.resource.GetAuthentication() != nil {
				t.Error("unused Secret was published after policy removal")
			}

			if rule := source.resource.GetModelRule(); rule != nil && (rule.GetTarget() == nil || rule.GetTarget().AuthenticationRef != "") {
				t.Error("explicit policy removal did not restore an anonymous target")
			}
		}
	})
}

func TestAuthenticationPublicationWaitsForCurrentDependencies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		old := s.authentications.List()
		policy := fixtures.policies.Items[0].DeepCopy()
		policy.Spec.APIKey.SecretRef.Name = "new-key"

		producers[reflect.TypeFor[*gatewayv1alpha1.BackendSecurityPolicy]()].Modify(policy)
		synctest.Wait()
		s.authentications = krt.NewStaticCollection(nil, old, krt.WithStop(t.Context().Done()))

		snapshot := s.readPublication()
		if !errors.Is(snapshot.authenticationErr, errCompilationPending) {
			t.Errorf("stale authentication error = %v, want pending", snapshot.authenticationErr)
		}

		if _, err := snapshot.httpConfig(); err != nil {
			t.Errorf("authentication convergence blocked ordinary HTTP: %v", err)
		}
	})
}

func TestStaleEntryCannotRestoreAnonymousDeletedBackend(t *testing.T) {
	for _, tt := range []struct {
		name     string
		deleting bool
	}{
		{name: "deleting", deleting: true},
		{name: "removed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixtures := authenticatedFixtures()
				s, producers := newCompilationTestSource(t, fixtures)
				startCompilationTestSource(t, s)
				synctest.Wait()
				before := s.readPublication()
				backend := fixtures.aiBackends.Items[0].DeepCopy()

				if tt.deleting {
					backend.DeletionTimestamp = new(metav1.Now())
					producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Modify(backend)
				} else {
					producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Delete(backend)
				}

				synctest.Wait()
				snapshot := s.readPublication()
				snapshot.tables = before.tables

				compiled := compileTestAITranslation(t, aiResourceTranslation{}, snapshot)
				for _, source := range compiled.sources {
					if rule := source.resource.GetModelRule(); rule != nil && rule.GetUnavailable() == nil {
						t.Error("stale entry restored an anonymous target for a removed backend")
					}
				}
			})
		})
	}
}

func authenticatedFixtures() resourceFixtures {
	fixtures := aiResourceSnapshot()
	credentials := securityPolicyFixtures()
	credentials.policies.Items[0].Spec.TargetRefs[0].Name = fixtures.aiBackends.Items[0].Name
	fixtures.policies = credentials.policies
	fixtures.secrets = credentials.secrets

	return fixtures
}
