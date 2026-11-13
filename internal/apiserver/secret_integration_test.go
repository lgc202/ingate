//go:build integration

package apiserver

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
)

// TestSecretHTTPContract 验证新接入的原生 Secret 在真实 HTTP、Watch 和 Namespace 下可读写。
func TestSecretHTTPContract(t *testing.T) {
	client, err := typedcorev1.NewForConfig(startAPIServer(t))
	if err != nil {
		t.Fatalf("create core client: %v", err)
	}

	ctx := t.Context()
	for _, namespace := range []string{"team-a", "team-b"} {
		if _, err := client.Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: namespace},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatalf("Create(Namespace %q): %v", namespace, err)
		}
	}

	resources := client.Secrets("team-a")
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "provider-key", Labels: map[string]string{"owner": "platform"}},
		StringData: map[string]string{"apiKey": "test-api-key"},
	}

	created, err := resources.Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create(Secret): %v", err)
	}

	if created.Type != corev1.SecretTypeOpaque || len(created.StringData) != 0 || string(created.Data["apiKey"]) != secret.StringData["apiKey"] {
		t.Error("Create(Secret) did not default Opaque or convert write-only stringData")
	}

	if created.Namespace != "team-a" || created.UID == "" || created.ResourceVersion == "" {
		t.Error("Create(Secret) did not allocate namespace, identity and version")
	}

	if _, err := client.Secrets("team-b").Create(ctx, secret.DeepCopy(), metav1.CreateOptions{}); err != nil {
		t.Fatalf("Create(Secret with same name in team-b): %v", err)
	}

	stream, err := resources.Watch(ctx, metav1.ListOptions{
		ResourceVersion: created.ResourceVersion,
		FieldSelector:   "metadata.name=provider-key",
	})
	if err != nil {
		t.Fatalf("Watch(Secret): %v", err)
	}

	t.Cleanup(stream.Stop)

	other := secret.DeepCopy()
	other.Name = "unselected"
	if _, err := resources.Create(ctx, other, metav1.CreateOptions{}); err != nil {
		t.Fatalf("Create(nonmatching Secret): %v", err)
	}

	next := created.DeepCopy()
	next.Data["apiKey"] = []byte("rotated-test-key")
	updated, err := resources.Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		t.Fatalf("Update(Secret): %v", err)
	}

	expectSecretEvent(t, stream, watch.Modified, updated.ResourceVersion)
	if _, err := resources.Update(ctx, created.DeepCopy(), metav1.UpdateOptions{}); !apierrors.IsConflict(err) {
		t.Errorf("Update(stale Secret) error = %v, want Conflict", err)
	}

	for _, tt := range []struct {
		name     string
		selector metav1.ListOptions
		want     int
	}{
		{name: "selected", selector: metav1.ListOptions{FieldSelector: "metadata.name=provider-key", LabelSelector: "owner=platform"}, want: 1},
		{name: "other namespace", selector: metav1.ListOptions{FieldSelector: "metadata.namespace=team-b"}},
		{name: "other label", selector: metav1.ListOptions{LabelSelector: "owner=other"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			list, err := resources.List(ctx, tt.selector)
			if err != nil {
				t.Fatalf("List(Secret): %v", err)
			}

			if len(list.Items) != tt.want {
				t.Errorf("List(Secret) count = %d, want %d", len(list.Items), tt.want)
			}
		})
	}

	if err := resources.Delete(ctx, secret.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("Delete(Secret): %v", err)
	}

	expectSecretEvent(t, stream, watch.Deleted, "")
	if _, err := resources.Get(ctx, secret.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("Get(deleted Secret) error = %v, want NotFound", err)
	}

	remaining, err := client.Secrets("team-b").Get(ctx, secret.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(Secret in team-b): %v", err)
	}

	if string(remaining.Data["apiKey"]) != secret.StringData["apiKey"] {
		t.Error("team-a updates changed the Secret in team-b")
	}
}

func TestSecretHTTPValidation(t *testing.T) {
	client, err := typedcorev1.NewForConfig(startAPIServer(t))
	if err != nil {
		t.Fatalf("create core client: %v", err)
	}

	resources := client.Secrets("team-a")
	_, err = resources.Create(t.Context(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "invalid-key"},
		Data:       map[string][]byte{"invalid/key": []byte("test-value")},
	}, metav1.CreateOptions{})
	if !apierrors.IsInvalid(err) {
		t.Errorf("Create(Secret with invalid data key) error = %v, want Invalid", err)
	}

	created, err := resources.Create(t.Context(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "immutable-key"},
		Immutable:  new(true),
		StringData: map[string]string{"apiKey": "test-key"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create(immutable Secret): %v", err)
	}

	next := created.DeepCopy()
	next.Data["apiKey"] = []byte("replacement-test-key")
	if _, err := resources.Update(t.Context(), next, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Errorf("Update(immutable Secret) error = %v, want Invalid", err)
	}
}

// TestSecretEncryptionAtRest 锁定自有 StorageFactory 与上游加密选项的实际接线。
func TestSecretEncryptionAtRest(t *testing.T) {
	options := integrationTestOptions(t)
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("create test encryption key: %v", err)
	}

	configuration := fmt.Sprintf(`apiVersion: apiserver.config.k8s.io/v1
kind: EncryptionConfiguration
resources:
  - resources: [secrets]
    providers:
      - aescbc:
          keys:
            - name: testing
              secret: %s
`, base64.StdEncoding.EncodeToString(key))
	path := filepath.Join(t.TempDir(), "encryption.yaml")
	if err := os.WriteFile(path, []byte(configuration), 0600); err != nil {
		t.Fatalf("write test encryption configuration: %v", err)
	}

	options.RecommendedOptions.Etcd.EncryptionProviderConfigFilepath = path
	client, err := typedcorev1.NewForConfig(startAPIServerWithOptions(t, options))
	if err != nil {
		t.Fatalf("create encrypted API core client: %v", err)
	}

	etcd, err := clientv3.New(clientv3.Config{Endpoints: options.RecommendedOptions.Etcd.StorageConfig.Transport.ServerList})
	if err != nil {
		t.Fatalf("create isolated etcd client: %v", err)
	}

	t.Cleanup(func() {
		if err := etcd.Close(); err != nil {
			t.Errorf("close isolated etcd client: %v", err)
		}
	})

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "provider-key"},
		StringData: map[string]string{"apiKey": "plaintext-test-api-key"},
	}
	if _, err := client.Secrets("team-a").Create(t.Context(), secret, metav1.CreateOptions{}); err != nil {
		t.Fatalf("Create(encrypted Secret): %v", err)
	}

	stored, err := etcd.Get(t.Context(), "/registry/secrets/team-a/provider-key")
	if err != nil {
		t.Fatalf("read raw Secret storage: %v", err)
	}

	if len(stored.Kvs) != 1 {
		t.Fatalf("raw Secret storage count = %d, want 1", len(stored.Kvs))
	}

	value := stored.Kvs[0].Value
	if !bytes.HasPrefix(value, []byte("k8s:enc:aescbc:v1:testing:")) {
		t.Error("Secret storage lacks the configured encryption prefix")
	}

	plaintext := secret.StringData["apiKey"]
	if bytes.Contains(value, []byte(plaintext)) || bytes.Contains(value, []byte(base64.StdEncoding.EncodeToString([]byte(plaintext)))) {
		t.Error("Secret storage contains the plaintext API key or its Base64 encoding")
	}

	loaded, err := client.Secrets("team-a").Get(t.Context(), secret.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(encrypted Secret): %v", err)
	}

	if string(loaded.Data["apiKey"]) != plaintext {
		t.Error("Get(encrypted Secret) did not decrypt the original API key")
	}
}

func expectSecretEvent(t *testing.T, stream watch.Interface, eventType watch.EventType, version string) {
	t.Helper()

	select {
	case event, ok := <-stream.ResultChan():
		if !ok {
			t.Fatal("Secret watch closed before the expected event")
		}

		secret, ok := event.Object.(*corev1.Secret)
		if !ok {
			t.Fatalf("Secret watch object = %T, want *corev1.Secret", event.Object)
		}

		if event.Type != eventType || secret.Name != "provider-key" || secret.Namespace != "team-a" {
			t.Errorf("Secret watch type/name/namespace = %s/%s/%s, want %s/provider-key/team-a", event.Type, secret.Name, secret.Namespace, eventType)
		}

		if version != "" && secret.ResourceVersion != version {
			t.Errorf("Secret watch version = %q, want %q", secret.ResourceVersion, version)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for Secret %s event", eventType)
	}
}
