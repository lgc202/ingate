//go:build integration

package apiserver

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
)

// TestSecretMetadataPatchContract 验证凭据管理使用的原生元数据读取与带版本 Merge Patch。
func TestSecretMetadataPatchContract(t *testing.T) {
	config := startAPIServer(t)
	core, err := typedcorev1.NewForConfig(config)
	if err != nil {
		t.Fatalf("create core client: %v", err)
	}

	meta, err := metadata.NewForConfig(config)
	if err != nil {
		t.Fatalf("create metadata client: %v", err)
	}

	if _, err := core.Namespaces().Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "credentials"}}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create credential Namespace: %v", err)
	}

	created, err := core.Secrets("credentials").Create(t.Context(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "key",
			Labels:      map[string]string{"owner": "retained"},
			Annotations: map[string]string{"other": "preserved"},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{"apiKey": []byte("sk-original"), "other": []byte("retained")},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create credential Secret: %v", err)
	}

	resources := meta.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace("credentials")
	for _, replace := range []bool{false, true} {
		patch := map[string]any{
			"metadata": map[string]any{
				"resourceVersion": created.ResourceVersion,
				"annotations":     map[string]string{"display-name": "new"},
			},
		}
		if replace {
			patch["data"] = map[string][]byte{"apiKey": []byte("sk-replacement")}
		}

		data, err := json.Marshal(patch)
		if err != nil {
			t.Fatalf("encode credential patch: %v", err)
		}

		updated, err := resources.Patch(t.Context(), "key", types.MergePatchType, data, metav1.PatchOptions{})
		if err != nil {
			t.Fatalf("metadata.Patch(replace=%t): %v", replace, err)
		}

		if updated.UID != created.UID || updated.ResourceVersion == created.ResourceVersion {
			t.Error("metadata patch did not preserve identity and advance version")
		}

		if _, err := resources.Patch(t.Context(), "key", types.MergePatchType, data, metav1.PatchOptions{}); !apierrors.IsConflict(err) {
			t.Errorf("metadata.Patch(stale version) error = %v, want Conflict", err)
		}

		stored, err := core.Secrets("credentials").Get(t.Context(), "key", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("read saved credential: %v", err)
		}

		wantKey := "sk-original"
		if replace {
			wantKey = "sk-replacement"
		}

		if string(stored.Data["apiKey"]) != wantKey || string(stored.Data["other"]) != "retained" || stored.Annotations["other"] != "preserved" || stored.Labels["owner"] != "retained" {
			t.Error("metadata patch did not preserve unrelated fields or apply optional key replacement")
		}

		created = stored
	}

	raw, err := core.RESTClient().Get().Namespace("credentials").Resource("secrets").Name("key").
		SetHeader("Accept", "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1").Do(t.Context()).Raw()
	if err != nil {
		t.Fatalf("read credential metadata response: %v", err)
	}

	var response struct {
		Kind string                     `json:"kind"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatalf("decode credential metadata response: %v", err)
	}

	if response.Kind != "PartialObjectMetadata" || response.Data != nil {
		t.Error("credential metadata response carried Secret data or the wrong kind")
	}

	for _, object := range []struct{ name, owner string }{
		{name: "key-2", owner: "retained"},
		{name: "foreign", owner: "other"},
	} {
		if _, err := core.Secrets("credentials").Create(t.Context(), &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: object.name, Labels: map[string]string{"owner": object.owner}},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatalf("create Secret %q for pagination: %v", object.name, err)
		}
	}

	var token string
	names := make(map[string]bool)
	for {
		listed, err := resources.List(t.Context(), metav1.ListOptions{LabelSelector: "owner=retained", Limit: 1, Continue: token})
		if err != nil {
			t.Fatalf("metadata.List(credential page): %v", err)
		}

		if len(listed.Items) > 1 {
			t.Errorf("metadata.List(limit=1) count = %d, want at most one object", len(listed.Items))
		}

		for _, item := range listed.Items {
			if names[item.Name] {
				t.Errorf("metadata.List(continue) repeated Secret %q", item.Name)
			}

			names[item.Name] = true
		}

		token = listed.Continue
		if token == "" {
			break
		}
	}

	if len(names) != 2 || !names["key"] || !names["key-2"] {
		t.Errorf("metadata.List(filtered pages) names = %v, want key and key-2", names)
	}
}

// TestMetadataDeleteCollection 验证 Namespace 清理所用原生客户端的真实内容协商和删除范围。
func TestMetadataDeleteCollection(t *testing.T) {
	config := startAPIServer(t)
	coreClient, err := typedcorev1.NewForConfig(config)
	if err != nil {
		t.Fatalf("create core client error = %v", err)
	}

	client, err := gatewayclient.NewForConfig(config)
	if err != nil {
		t.Fatalf("create Gateway client error = %v", err)
	}

	metadataClient, err := metadata.NewForConfig(config)
	if err != nil {
		t.Fatalf("create metadata client error = %v", err)
	}

	ctx := t.Context()
	for _, name := range []string{"team-a", "team-b"} {
		if _, err := coreClient.Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatalf("Create(Namespace %q) error = %v", name, err)
		}
	}

	for _, tt := range []struct {
		namespace, name, owner string
	}{
		{namespace: "team-a", name: "selected", owner: "cleanup"},
		{namespace: "team-a", name: "retained", owner: "other"},
		{namespace: "team-b", name: "selected", owner: "cleanup"},
	} {
		_, err := client.GatewayV1alpha1().Backends(tt.namespace).Create(ctx, &gatewayv1alpha1.Backend{
			ObjectMeta: metav1.ObjectMeta{Name: tt.name, Labels: map[string]string{"owner": tt.owner}},
			Spec: gatewayv1alpha1.BackendSpec{
				Endpoints: []gatewayv1alpha1.Endpoint{{Address: "127.0.0.1", Port: 8080, Weight: 1}},
			},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("Create(Backend %s/%s) error = %v", tt.namespace, tt.name, err)
		}
	}

	resources := metadataClient.Resource(gatewayv1alpha1.SchemeGroupVersion.WithResource("backends")).Namespace("team-a")
	if err := resources.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{LabelSelector: "owner=cleanup"}); err != nil {
		t.Fatalf("metadata.DeleteCollection(team-a, owner=cleanup) error = %v, want nil", err)
	}

	if _, err := client.GatewayV1alpha1().Backends("team-a").Get(ctx, "selected", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("Get(deleted Backend team-a/selected) error = %v, want NotFound", err)
	}

	for _, tt := range []struct{ namespace, name string }{
		{namespace: "team-a", name: "retained"},
		{namespace: "team-b", name: "selected"},
	} {
		if _, err := client.GatewayV1alpha1().Backends(tt.namespace).Get(ctx, tt.name, metav1.GetOptions{}); err != nil {
			t.Errorf("Get(retained Backend %s/%s) error = %v, want nil", tt.namespace, tt.name, err)
		}
	}

	if err := resources.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{}); err != nil {
		t.Fatalf("metadata.DeleteCollection(team-a, all) error = %v, want nil", err)
	}

	remaining, err := resources.List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatalf("metadata.List(team-a after cleanup) error = %v", err)
	}

	if len(remaining.Items) != 0 {
		t.Errorf("metadata.List(team-a after cleanup) count = %d, want 0", len(remaining.Items))
	}
}
