package server_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestDiscoverAIBackendModelsUsesInlineAuthentication(t *testing.T) {
	const apiKey = "models-upstream-secret"
	const path = "/api/admin/v1/namespaces/team-a/ai-backends/models:discoverModels"
	for _, tt := range []struct {
		name       string
		policy     *gatewayv1alpha1.UpstreamSecurityPolicy
		wantBearer string
		wantCustom string
		wantStatus int
	}{
		{name: "default bearer", policy: testSecurityPolicy("cred-1"), wantBearer: "Bearer " + apiKey, wantStatus: http.StatusOK},
		{name: "custom", policy: customDiscoveryPolicy("X-API-Key", "Token "), wantCustom: "Token " + apiKey, wantStatus: http.StatusOK},
		{name: "empty prefix", policy: customDiscoveryPolicy("Authorization", ""), wantBearer: apiKey, wantStatus: http.StatusOK},
		{name: "missing credential", policy: testSecurityPolicy("missing"), wantStatus: http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls.Add(1)
				if req.Method != http.MethodGet || req.URL.Path != "/compat/models" {
					t.Errorf("upstream request = %s %s, want GET /compat/models", req.Method, req.URL.Path)
				}

				if req.Header.Get("Authorization") != tt.wantBearer || req.Header.Get("X-API-Key") != tt.wantCustom {
					t.Error("upstream received unexpected credentials")
				}

				_, _ = w.Write([]byte(`{"data":[{"id":"chat"},{"id":"echo","owned_by":"` + apiKey + `"}]}`))
			}))
			t.Cleanup(peer.Close)
			httpServer, client := newDiscoveryTestServer(apiKey)
			seedDiscoveryBackend(t, client, peer)
			models := &gatewayv1alpha1.AIBackend{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models"},
				Spec: gatewayv1alpha1.AIBackendSpec{
					BackendRef:     gatewayv1alpha1.BackendReference{Name: "network"},
					Schema:         gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/compat"},
					SecurityPolicy: tt.policy,
				},
			}
			if _, err := client.GatewayV1alpha1().AIBackends("team-a").Create(t.Context(), models, metav1.CreateOptions{}); err != nil {
				t.Fatalf("seed AIBackend: %v", err)
			}

			response := requestResource(httpServer, http.MethodPost, path, "{}")

			requireHTTPStatus(t, response, tt.wantStatus)
			if strings.Contains(response.Body.String(), apiKey) {
				t.Error("model discovery response exposed the API key")
			}

			if tt.wantStatus != http.StatusOK {
				assertErrorReason(t, response, "AI_BACKEND_DISCOVERY_AUTH_FAILED")
				if got := calls.Load(); got != 0 {
					t.Errorf("upstream calls with unavailable credential = %d, want 0", got)
				}

				return
			}

			var reply adminv1.DiscoverAIBackendModelsReply
			decodeReply(t, response, &reply)
			if got := reply.GetModels(); len(got) != 1 || got[0].GetId() != "chat" {
				t.Errorf("models = %v, want [chat]", got)
			}
		})
	}
}

func newDiscoveryTestServer(apiKey string) (*kratoshttp.Server, *clientfake.Clientset) {
	core := corefake.NewSimpleClientset(
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a", Name: "cred-1",
				Labels: map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{"apiKey": []byte(apiKey)},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a", Name: "invalid",
				Labels: map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{"apiKey": []byte("invalid key")},
		},
	)
	credentials := repository.NewCredential(core.CoreV1(), summaryCredentialMetadata())
	allow := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }
	httpServer, _, client := newTestServersWithUpstreamCredentials(allow, nil, handler.NewNamespace(nil), handler.NewCredential(nil), nil, credentials)

	return httpServer, client
}

func seedDiscoveryBackend(t *testing.T, client *clientfake.Clientset, peer *httptest.Server) {
	t.Helper()

	backends := client.GatewayV1alpha1().Backends("team-a")
	port := peer.Listener.Addr().(*net.TCPAddr).Port
	network := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "network"},
		Spec: gatewayv1alpha1.BackendSpec{
			Endpoints: []gatewayv1alpha1.Endpoint{{Address: "127.0.0.1", Port: int32(port), Weight: 1}},
		},
	}
	if _, err := backends.Create(t.Context(), network, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed network backend: %v", err)
	}

	empty := &gatewayv1alpha1.Backend{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "empty"}}
	if _, err := backends.Create(t.Context(), empty, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed empty backend: %v", err)
	}
}

func customDiscoveryPolicy(header, prefix string) *gatewayv1alpha1.UpstreamSecurityPolicy {
	policy := testSecurityPolicy("cred-1")
	policy.APIKey.Header = header
	policy.APIKey.Prefix = ptr.To(prefix)

	return policy
}
