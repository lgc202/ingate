package aibackend

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corefake "k8s.io/client-go/kubernetes/fake"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

type probeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f probeRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDiscoverModelsUsesCurrentTLSAndFiltersResponse(t *testing.T) {
	svc := newDiscoveryService(&gatewayv1alpha1.UpstreamSecurityPolicy{
		Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "cred-1"},
		},
	})
	var gotSNI string
	svc.probeClient = func(tlsServerName string) *http.Client {
		gotSNI = tlsServerName

		return &http.Client{
			Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Path != "/models" {
					t.Errorf("unexpected probe request: %s %s", req.Method, req.URL.String())
				}

				if req.Host != "models.example.test" {
					t.Errorf("probe Host = %q, want models.example.test", req.Host)
				}

				if req.Header.Get("Authorization") != "Bearer sk-upstream-secret" {
					t.Error("probe Authorization header missing or wrong")
				}

				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{"data":[
						{"id":"reasoner","owned_by":"owner"},
						{"id":"chat","owned_by":"owner"},
						{"id":"chat","owned_by":"duplicate"},
						{"id":"   ","owned_by":"blank"},
						{"id":"sk-upstream-secret","owned_by":"echo"}
					]}`)),
				}, nil
			}),
		}
	}

	models, err := svc.DiscoverModels(t.Context(), "team-a", "models")
	if err != nil {
		t.Fatalf("DiscoverModels() error = %v, want nil", err)
	}

	if gotSNI != "models.example.test" {
		t.Errorf("tlsServerName = %q, want models.example.test", gotSNI)
	}

	want := []DiscoveredModel{{ID: "chat", OwnedBy: "owner"}, {ID: "reasoner", OwnedBy: "owner"}}
	if diff := cmp.Diff(want, models); diff != "" {
		t.Errorf("DiscoverModels() mismatch (-want +got):\n%s", diff)
	}
}

func TestDiscoverModelsMapsUpstreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, body: "private response", wantErr: ErrDiscoveryAuthFailed},
		{name: "redirect blocked", statusCode: http.StatusFound, wantErr: ErrDiscoveryFailed},
		{name: "invalid json", statusCode: http.StatusOK, body: "private response", wantErr: ErrDiscoveryFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newDiscoveryService(nil)
			svc.probeClient = func(string) *http.Client {
				return &http.Client{
					Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
						if req.Header.Get("Authorization") != "" {
							t.Error("anonymous probe unexpectedly sent Authorization")
						}

						return &http.Response{
							StatusCode: tc.statusCode,
							Body:       io.NopCloser(strings.NewReader(tc.body)),
						}, nil
					}),
				}
			}

			_, err := svc.DiscoverModels(t.Context(), "team-a", "models")
			if !errors.Is(err, tc.wantErr) || strings.Contains(err.Error(), "private response") {
				t.Errorf("DiscoverModels(%s) error = %v, want %v with no upstream details", tc.name, err, tc.wantErr)
			}
		})
	}
}

func newDiscoveryService(policy *gatewayv1alpha1.UpstreamSecurityPolicy) *Service {
	gwClient := clientfake.NewSimpleClientset(
		&gatewayv1alpha1.AIBackend{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models"},
			Spec: gatewayv1alpha1.AIBackendSpec{
				BackendRef:     gatewayv1alpha1.BackendReference{Name: "network"},
				Schema:         gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/"},
				SecurityPolicy: policy,
			},
		},
		&gatewayv1alpha1.Backend{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "network"},
			Spec: gatewayv1alpha1.BackendSpec{
				Endpoints: []gatewayv1alpha1.Endpoint{{Address: "192.0.2.1", Port: 443, Weight: 1}},
				TLS:       &gatewayv1alpha1.BackendTLSSettings{SNI: "models.example.test"},
			},
		},
	)
	coreClient := corefake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a",
			Name:      "cred-1",
			Labels:    map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{"apiKey": []byte("sk-upstream-secret")},
	})

	return New(
		repository.NewAIBackend(gwClient.GatewayV1alpha1(), nil),
		repository.NewBackend(gwClient.GatewayV1alpha1(), nil),
		repository.NewCredential(coreClient.CoreV1(), nil),
	)
}
