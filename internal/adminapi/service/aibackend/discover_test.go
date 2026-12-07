package aibackend

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	corefake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	mysqlstore "github.com/lgc202/ingate/internal/adminapi/repository/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

type probeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f probeRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDiscoverModelsWithAuthTLSAndSorting(t *testing.T) {
	store, mock := newDiscoverySQLMock(t)
	createdAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	mock.ExpectQuery("FROM `aibackends` WHERE namespace = \\? AND name =").
		WithArgs("team-a", "ai-deepseek", 1).
		WillReturnRows(sqlmock.NewRows([]string{
			"namespace", "name", "display_name", "backend_name", "schema_name", "schema_prefix", "version", "created_at",
		}).AddRow("team-a", "ai-deepseek", "DeepSeek", "net-deepseek", "OpenAI", "/", "3", createdAt))

	mock.ExpectBegin()
	mock.ExpectQuery("FROM `backends` WHERE namespace = \\? AND name =").
		WithArgs("team-a", "net-deepseek", 1).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "namespace", "name", "display_name", "tls", "version", "created_at",
		}).AddRow(7, "team-a", "net-deepseek", "DeepSeek Net", `{"sni":"api.deepseek.com","wellKnownCACertificates":"System"}`, "4", createdAt))
	mock.ExpectQuery("FROM `backend_endpoints` WHERE backend_id =").
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"id", "backend_id", "address", "port", "weight"}).
			AddRow(1, 7, "api.deepseek.com", 443, 1))
	mock.ExpectCommit()

	gwClient := clientfake.NewSimpleClientset(&gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "pol-1", ResourceVersion: "1"},
		Spec: gatewayv1alpha1.BackendSecurityPolicySpec{
			TargetRefs: []gatewayv1alpha1.LocalPolicyTargetReference{{Group: "gateway.ingate.io", Kind: "AIBackend", Name: "ai-deepseek"}},
			Type:       gatewayv1alpha1.BackendSecurityPolicyTypeAPIKey,
			APIKey:     &gatewayv1alpha1.BackendSecurityPolicyAPIKey{SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "cred-1"}},
		},
	})
	coreClient := corefake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a",
			Name:      "cred-1",
			Labels:    map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
		},
		Data: map[string][]byte{"apiKey": []byte("sk-upstream-secret")},
	})
	metaClient := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())

	svc := New(
		repository.NewAIBackend(gwClient.GatewayV1alpha1(), store),
		repository.NewBackend(gwClient.GatewayV1alpha1(), store),
		repository.NewBackendSecurityPolicy(gwClient.GatewayV1alpha1()),
		repository.NewCredential(coreClient.CoreV1(), metaClient),
	)

	var gotSNI string
	svc.probeClient = func(tlsServerName string) *http.Client {
		gotSNI = tlsServerName

		return &http.Client{
			Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Path != "/models" {
					t.Errorf("unexpected probe request: %s %s", req.Method, req.URL.String())
				}

				if req.Host != "api.deepseek.com" {
					t.Errorf("probe Host = %q, want api.deepseek.com", req.Host)
				}

				if req.Header.Get("Authorization") != "Bearer sk-upstream-secret" {
					t.Errorf("probe Authorization header missing or wrong")
				}

				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{
						"object": "list",
						"data": [
							{"id": "deepseek-reasoner", "owned_by": "deepseek"},
							{"id": "deepseek-chat", "owned_by": "deepseek"},
							{"id": "deepseek-chat", "owned_by": "duplicate"},
							{"id": "   ", "owned_by": "blank"}
						]
					}`)),
				}, nil
			}),
		}
	}

	models, err := svc.DiscoverModels(t.Context(), "team-a", "ai-deepseek")
	if err != nil {
		t.Fatalf("DiscoverModels() error = %v, want nil", err)
	}

	if gotSNI != "api.deepseek.com" {
		t.Errorf("tlsServerName = %q, want api.deepseek.com", gotSNI)
	}

	if len(models) != 2 || models[0].ID != "deepseek-chat" || models[1].ID != "deepseek-reasoner" {
		t.Fatalf("DiscoverModels() = %+v, want sorted [deepseek-chat, deepseek-reasoner]", models)
	}
}

func TestDiscoverModelsErrorsAndAuthFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
		wantErr    error
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, body: `{"error":"bad key"}`, wantErr: ErrDiscoveryAuthFailed},
		{name: "redirect blocked", statusCode: http.StatusFound, body: ``, wantErr: ErrDiscoveryFailed},
		{name: "invalid json", statusCode: http.StatusOK, body: `{not-json`, wantErr: ErrDiscoveryFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, mock := newDiscoverySQLMock(t)
			createdAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

			mock.ExpectQuery("FROM `aibackends` WHERE namespace = \\? AND name =").
				WithArgs("team-a", "ai-local", 1).
				WillReturnRows(sqlmock.NewRows([]string{
					"namespace", "name", "display_name", "backend_name", "schema_name", "schema_prefix", "version", "created_at",
				}).AddRow("team-a", "ai-local", "Local", "net-local", "OpenAI", "/v1", "1", createdAt))

			mock.ExpectBegin()
			mock.ExpectQuery("FROM `backends` WHERE namespace = \\? AND name =").
				WithArgs("team-a", "net-local", 1).
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "namespace", "name", "display_name", "tls", "version", "created_at",
				}).AddRow(2, "team-a", "net-local", "Local Net", nil, "1", createdAt))
			mock.ExpectQuery("FROM `backend_endpoints` WHERE backend_id =").
				WithArgs(2).
				WillReturnRows(sqlmock.NewRows([]string{"id", "backend_id", "address", "port", "weight"}).
					AddRow(1, 2, "127.0.0.1", 11434, 1))
			mock.ExpectCommit()

			gwClient := clientfake.NewSimpleClientset()
			coreClient := corefake.NewSimpleClientset()
			metaClient := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
			svc := New(
				repository.NewAIBackend(gwClient.GatewayV1alpha1(), store),
				repository.NewBackend(gwClient.GatewayV1alpha1(), store),
				repository.NewBackendSecurityPolicy(gwClient.GatewayV1alpha1()),
				repository.NewCredential(coreClient.CoreV1(), metaClient),
			)
			svc.probeClient = func(string) *http.Client {
				return &http.Client{
					Transport: probeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
						if req.URL.Path != "/v1/models" {
							t.Errorf("probe path = %q, want /v1/models", req.URL.Path)
						}

						if req.Header.Get("Authorization") != "" {
							t.Errorf("anonymous probe unexpectedly sent Authorization header")
						}

						return &http.Response{
							StatusCode: tc.statusCode,
							Body:       io.NopCloser(strings.NewReader(tc.body)),
						}, nil
					}),
				}
			}

			_, err := svc.DiscoverModels(t.Context(), "team-a", "ai-local")
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("DiscoverModels(%s) error = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

func newDiscoverySQLMock(t *testing.T) (*mysqlstore.Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New(): %v", err)
	}

	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet SQL expectations: %v", err)
		}

		_ = db.Close()
	})

	gormDB, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      db,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open(): %v", err)
	}

	return mysqlstore.New(gormDB), mock
}
