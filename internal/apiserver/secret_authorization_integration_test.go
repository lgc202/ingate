//go:build integration

package apiserver

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TestSecretDelegatedAuthorization 通过上游 TokenReview/SAR 链验证 Secret 的身份、空间和操作权限。
// 授权服务使用隔离 HTTPS 替身，测试不依赖宿主 Kubernetes 或部署环境的权限配置。
func TestSecretDelegatedAuthorization(t *testing.T) {
	webhook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveSecretAccessReview(t, w, r)
	}))
	t.Cleanup(webhook.Close)

	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: webhook.Certificate().Raw})
	config := clientcmdapi.Config{
		Clusters: map[string]*clientcmdapi.Cluster{
			"review": {Server: webhook.URL, CertificateAuthorityData: ca},
		},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"review": {}},
		Contexts: map[string]*clientcmdapi.Context{
			"review": {Cluster: "review", AuthInfo: "review"},
		},
		CurrentContext: "review",
	}
	path := filepath.Join(t.TempDir(), "review.kubeconfig")
	if err := clientcmd.WriteToFile(config, path); err != nil {
		t.Fatalf("write isolated review kubeconfig: %v", err)
	}

	options := integrationTestOptions(t)
	defaults, err := NewOptions()
	if err != nil {
		t.Fatalf("NewOptions(): %v", err)
	}

	options.RecommendedOptions.Authentication = defaults.RecommendedOptions.Authentication
	options.RecommendedOptions.Authentication.RemoteKubeConfigFile = path
	options.RecommendedOptions.Authentication.SkipInClusterLookup = true
	options.RecommendedOptions.Authorization = defaults.RecommendedOptions.Authorization
	options.RecommendedOptions.Authorization.RemoteKubeConfigFile = path
	serverConfig := startAPIServerWithOptions(t, options)
	adminConfig := rest.CopyConfig(serverConfig)
	adminConfig.BearerToken = "test-admin"
	admin, err := typedcorev1.NewForConfig(adminConfig)
	if err != nil {
		t.Fatalf("create admin core client: %v", err)
	}

	ctx := t.Context()
	for _, namespace := range []string{"team-a", "team-b"} {
		if _, err := admin.Secrets(namespace).Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "provider-key"},
			StringData: map[string]string{"apiKey": "test-key"},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatalf("admin Create(Secret %s): %v", namespace, err)
		}
	}

	readerConfig := rest.CopyConfig(serverConfig)
	readerConfig.BearerToken = "test-reader"
	reader, err := typedcorev1.NewForConfig(readerConfig)
	if err != nil {
		t.Fatalf("create Secret reader: %v", err)
	}

	if _, err := reader.Secrets("team-a").Get(ctx, "provider-key", metav1.GetOptions{}); err != nil {
		t.Errorf("reader Get(Secret team-a) error = %v, want nil", err)
	}

	if _, err := reader.Secrets("team-a").List(ctx, metav1.ListOptions{}); err != nil {
		t.Errorf("reader List(Secret team-a) error = %v, want nil", err)
	}

	if _, err := reader.Secrets("team-b").Get(ctx, "provider-key", metav1.GetOptions{}); !apierrors.IsForbidden(err) {
		t.Errorf("reader Get(Secret team-b) error = %v, want Forbidden", err)
	}

	if _, err := reader.Secrets("").List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(err) {
		t.Errorf("reader List(all Secrets) error = %v, want Forbidden", err)
	}

	if err := reader.Secrets("team-a").Delete(ctx, "provider-key", metav1.DeleteOptions{}); !apierrors.IsForbidden(err) {
		t.Errorf("reader Delete(Secret) error = %v, want Forbidden", err)
	}

	for _, token := range []string{"", "invalid-test-token"} {
		deniedConfig := rest.CopyConfig(serverConfig)
		deniedConfig.BearerToken = token
		denied, err := typedcorev1.NewForConfig(deniedConfig)
		if err != nil {
			t.Fatalf("create denied core client: %v", err)
		}

		_, err = denied.Secrets("team-a").Get(ctx, "provider-key", metav1.GetOptions{})
		if !apierrors.IsForbidden(err) && !apierrors.IsUnauthorized(err) {
			t.Errorf("untrusted Get(Secret) error = %v, want Forbidden or Unauthorized", err)
		}
	}

	if _, err := admin.Secrets("team-a").Get(ctx, "provider-key", metav1.GetOptions{}); err != nil {
		t.Errorf("admin Get(Secret after denied delete) error = %v, want retained", err)
	}
}

func serveSecretAccessReview(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/apis/authentication.k8s.io/v1/tokenreviews":
		var review authenticationv1.TokenReview
		if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
			t.Errorf("decode TokenReview: %v", err)
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		review.TypeMeta = metav1.TypeMeta{APIVersion: authenticationv1.SchemeGroupVersion.String(), Kind: "TokenReview"}
		switch review.Spec.Token {
		case "test-admin", "test-reader":
			review.Status.Authenticated = true
			review.Status.User.Username = review.Spec.Token
		}

		review.Spec = authenticationv1.TokenReviewSpec{}
		if err := json.NewEncoder(w).Encode(&review); err != nil {
			t.Errorf("encode TokenReview response: %v", err)
		}
	case "/apis/authorization.k8s.io/v1/subjectaccessreviews":
		var review authorizationv1.SubjectAccessReview
		if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
			t.Errorf("decode SubjectAccessReview: %v", err)
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		review.TypeMeta = metav1.TypeMeta{APIVersion: authorizationv1.SchemeGroupVersion.String(), Kind: "SubjectAccessReview"}
		attributes := review.Spec.ResourceAttributes
		review.Status.Allowed = review.Spec.User == "test-admin"
		if review.Spec.User == "test-reader" && attributes != nil {
			readOnly := attributes.Verb == "get" || attributes.Verb == "list" || attributes.Verb == "watch"
			review.Status.Allowed = attributes.Group == "" && attributes.Resource == "secrets" && attributes.Namespace == "team-a" && readOnly
		}

		if err := json.NewEncoder(w).Encode(&review); err != nil {
			t.Errorf("encode SubjectAccessReview response: %v", err)
		}
	default:
		t.Errorf("unexpected access review path = %q", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}
