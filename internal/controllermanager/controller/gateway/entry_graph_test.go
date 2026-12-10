package gateway

import (
	"crypto/x509"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestEntryGraphRecoversMissingReferencesAndGatewayOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		missing := *fixtures.gateways.Items[0].DeepCopy()
		fixtures.gateways.Items = nil
		network := fixtures.backends.Items[0]
		fixtures.backends.Items = fixtures.backends.Items[1:]
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)

		// 另一个 Namespace 的同名 Gateway 不得满足父引用。
		other := *missing.DeepCopy()
		other.Namespace = "team-b"
		fixtures.gateways.Items = append(fixtures.gateways.Items, other)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(other.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)

		fixtures.gateways.Items = append(fixtures.gateways.Items, missing)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(missing.DeepCopy())
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Delete(other.DeepCopy())
		fixtures.gateways.Items = fixtures.gateways.Items[1:]
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		ai, err := s.readPublication().aiConfig()
		if err != nil || len(ai.Backends) != 0 {
			t.Fatalf("missing network protocol bindings/error = %+v/%v, want empty and nil", ai.Backends, err)
		}

		fixtures.backends.Items = append(fixtures.backends.Items, network)
		producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()].Add(network.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		ai, err = s.readPublication().aiConfig()
		if err != nil || len(ai.Backends) != 1 {
			t.Fatalf("recovered protocol bindings/error = %+v/%v, want one and nil", ai.Backends, err)
		}

		contender := *missing.DeepCopy()
		contender.Name = "later"
		contender.CreationTimestamp = metav1.NewTime(missing.CreationTimestamp.Add(time.Second))
		fixtures.gateways.Items = append(fixtures.gateways.Items, contender)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(contender.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		if len(s.readPublication().http.gatewayConflicts) != 1 {
			t.Fatal("conflicting Gateway was not rejected")
		}

		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Delete(missing.DeepCopy())
		fixtures.gateways.Items = fixtures.gateways.Items[1:]
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		if len(s.readPublication().http.gatewayConflicts) != 0 || s.readPublication().http.gateways[0].Name != "later" {
			t.Error("deleting prior owner did not admit waiting Gateway")
		}
	})
}

func TestEntryGraphChecksAICollisionsWithinEachEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		mcp := &fixtures.mcpRoutes.Items[0]
		mcp.Spec.Path = new("/v1/responses")
		mcp.Spec.ParentRefs[0].SectionName = "ops"
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()

		// 模型入口在 api，MCP 在 ops；相同路径不构成跨入口冲突。
		assertEntryConfigs(t, s, fixtures)

		mcp.Spec.ParentRefs = []gatewayv1alpha1.ParentReference{{Name: "public"}, {Name: "public", SectionName: "api"}}
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Modify(mcp.DeepCopy())
		synctest.Wait()

		p := s.readPublication()

		if _, err := p.aiConfig(); err == nil {
			t.Error("same-entry AI collision accepted, want compilation error")
		}

		if got := len(p.httpConfig().Listeners); got != 2 {
			t.Errorf("HTTP listeners during AI collision = %d, want 2", got)
		}

		var attached int
		for _, table := range p.tables {
			if table.mcps["team-a/tools"] != nil {
				attached++
			}
		}

		if attached != 0 {
			t.Errorf("invalid AI config attached MCP routes to %d entries, want none", attached)
		}

		mcp.Spec.Path = new("/mcp")
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Modify(mcp.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
	})
}

func TestListenerCertificateValidityBoundaries(t *testing.T) {
	const hostname = "api.example.com"
	starts := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	expires := starts.Add(time.Hour)
	certificate := &credentialSecret{
		key: types.NamespacedName{Namespace: "team-a", Name: "edge"},
		tls: &dataplane.ListenerTLSSettings{Name: "tls/team-a/edge"},
		leaf: &x509.Certificate{
			DNSNames:  []string{hostname},
			NotBefore: starts.Add(-time.Hour),
			NotAfter:  expires.Add(time.Hour),
		},
		notBefore: starts,
		notAfter:  expires,
	}
	secrets := map[string]*credentialSecret{certificate.ResourceName(): certificate}
	entry := &entryTable{entry: &listenerEntry{
		origin: metav1.ObjectMeta{Namespace: "team-a", Name: "public"},
		listener: gatewayv1alpha1.Listener{
			Name: "https", Protocol: gatewayv1alpha1.ProtocolHTTPS, Port: 443, Hostname: hostname,
			TLS: &gatewayv1alpha1.ListenerTLSConfig{
				CertificateRefs: []gatewayv1alpha1.SecretObjectReference{{Name: "edge"}},
			},
		},
	}}

	for _, tt := range []struct {
		name      string
		now       time.Time
		nextCheck time.Time
		published bool
	}{
		{name: "not yet valid", now: starts.Add(-time.Second), nextCheck: starts},
		{name: "valid", now: starts, nextCheck: expires, published: true},
		{name: "expired", now: expires},
	} {
		t.Run(tt.name, func(t *testing.T) {
			certificates, nextCheck := listenerCertificates([]*entryTable{entry}, secrets, tt.now)
			if published := certificates[entry.entry.ResourceName()] != nil; published != tt.published {
				t.Errorf("published = %t, want %t", published, tt.published)
			}

			if !nextCheck.Equal(tt.nextCheck) {
				t.Errorf("next check = %v, want %v", nextCheck, tt.nextCheck)
			}
		})
	}
}

func twoEntryFixtures() resourceFixtures {
	fixtures := aiResourceSnapshot()
	fixtures.gateways.Items[0].Spec.Listeners = append(fixtures.gateways.Items[0].Spec.Listeners, listener("ops", 9090, "ops.example.com"))
	for i, section := range []string{"api", "api", "ops"} {
		name := []string{"ordinary", "other", "operations"}[i]
		route := routeResource(name, int64(i+3), "public", section, "model-network", gatewayv1alpha1.PathMatchPrefix)
		route.Namespace = "team-a"
		if section == "ops" {
			route.Spec.Rules[0].BackendRefs[0].Name = "tools-network"
		}

		fixtures.httpRoutes.Items = append(fixtures.httpRoutes.Items, route)
	}

	return fixtures
}

func assertEntryConfigs(t *testing.T, s *compilationSource, fixtures resourceFixtures) {
	t.Helper()
	want := fixtures.compiled()
	wantHTTP := compile(resolve(want.gateways.Items, want.httpRoutes, want.backends))
	p := s.readPublication()
	gotHTTP := p.httpConfig()

	if diff := cmp.Diff(wantHTTP, gotHTTP); diff != "" {
		t.Fatalf("entry HTTP mismatch (-want +got):\n%s", diff)
	}

	wantAI, err := compileAI(want)
	if err != nil {
		t.Fatalf("compileAI(reference) error = %v, want nil", err)
	}

	gotAI, err := p.aiConfig()
	if err != nil {
		t.Fatalf("aiConfig() error = %v, want nil", err)
	}

	if diff := cmp.Diff(wantAI, gotAI); diff != "" {
		t.Fatalf("entry AI mismatch (-want +got):\n%s", diff)
	}
}
