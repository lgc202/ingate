//go:build integration

package apiserver

import (
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
)

func TestConsumerKeyHTTPValidationAndImmutability(t *testing.T) {
	config := startAPIServer(t)
	client, err := gatewayclient.NewForConfig(config)
	if err != nil {
		t.Fatalf("create Gateway client: %v", err)
	}

	consumers := client.GatewayV1alpha1().Consumers("team-a")
	owner, err := consumers.Create(t.Context(), &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Name: "client-a"},
		Spec:       gatewayv1alpha1.ConsumerSpec{DisplayName: "客服客户端"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create(Consumer): %v", err)
	}

	resources := client.GatewayV1alpha1().ConsumerKeys("team-a")
	key := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Name: "consumerkey-test",
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(),
				Kind:       "Consumer",
				Name:       owner.Name,
				UID:        owner.UID,
			}},
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName:  "客服生产密钥",
			KeyPrefix:    "sk-ig-a8f3k2",
			KeyHash:      "sha256:" + strings.Repeat("a", 64),
			Enabled:      true,
			ConsumerName: "client-a",
		},
	}

	created, err := resources.Create(t.Context(), key, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create(ConsumerKey): %v", err)
	}

	if created.Namespace != "team-a" || created.Generation != 1 || created.Spec.KeyPrefix != "sk-ig-a8f3k2" {
		t.Errorf("Create(ConsumerKey) = %+v, want team-a generation 1", created)
	}

	matching, err := resources.List(t.Context(), metav1.ListOptions{FieldSelector: "spec.consumerName=client-a"})
	if err != nil || len(matching.Items) != 1 || matching.Items[0].Name != created.Name {
		t.Fatalf("list ConsumerKey for owner = %v, %v", matching, err)
	}

	other, err := resources.List(t.Context(), metav1.ListOptions{FieldSelector: "spec.consumerName=client-b"})
	if err != nil || len(other.Items) != 0 {
		t.Fatalf("list ConsumerKey for another owner = %v, %v", other, err)
	}

	wrongOwner, err := resources.List(t.Context(), metav1.ListOptions{
		FieldSelector: "spec.consumerName=client-a,metadata.ownerReferences.uid=another-uid",
	})
	if err != nil || len(wrongOwner.Items) != 0 {
		t.Fatalf("list ConsumerKey for another owner instance = %v, %v", wrongOwner, err)
	}

	sameOwner, err := resources.List(t.Context(), metav1.ListOptions{
		FieldSelector: "spec.consumerName=client-a,metadata.ownerReferences.uid=" + string(owner.UID),
	})
	if err != nil || len(sameOwner.Items) != 1 || sameOwner.Items[0].Name != created.Name {
		t.Fatalf("list ConsumerKey for current owner instance = %v, %v", sameOwner, err)
	}

	mutable := created.DeepCopy()
	mutable.Spec.Enabled = false
	mutable.Spec.DisplayName = "已停用"
	updated, err := resources.Update(t.Context(), mutable, metav1.UpdateOptions{})
	if err != nil {
		t.Fatalf("Update(ConsumerKey mutable fields): %v", err)
	}

	if updated.Spec.Enabled || updated.Generation != 2 {
		t.Errorf("Update(ConsumerKey) = (enabled=%v, gen=%d), want false/2", updated.Spec.Enabled, updated.Generation)
	}

	mutatedHash := updated.DeepCopy()
	mutatedHash.Spec.KeyHash = "sha256:" + strings.Repeat("b", 64)
	if _, err := resources.Update(t.Context(), mutatedHash, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Errorf("Update(ConsumerKey immutable keyHash) error = %v, want Invalid", err)
	}

	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatalf("create dynamic client: %v", err)
	}

	dynamicResources := dynamicClient.Resource(gatewayv1alpha1.SchemeGroupVersion.WithResource("consumerkeys")).Namespace("team-a")
	body, err := runtime.DefaultUnstructuredConverter.ToUnstructured(key)
	if err != nil {
		t.Fatalf("convert ConsumerKey: %v", err)
	}

	body["spec"].(map[string]any)["plaintextKey"] = "sk-ig-never-store"
	resource := &unstructured.Unstructured{Object: body}
	resource.SetAPIVersion(gatewayv1alpha1.SchemeGroupVersion.String())
	resource.SetKind("ConsumerKey")
	resource.SetName("strict-reject-plaintext")

	if _, err := dynamicResources.Create(t.Context(), resource, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}); !apierrors.IsBadRequest(err) {
		t.Errorf("strict Create(ConsumerKey with plaintextKey) error = %v, want BadRequest", err)
	}
}
