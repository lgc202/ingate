package validation

import (
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestValidateConsumerKey(t *testing.T) {
	valid := &gateway.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "consumerkey-1", OwnerReferences: testConsumerKeyOwner()},
		Spec: gateway.ConsumerKeySpec{
			DisplayName:  "客服生产密钥",
			KeyPrefix:    "sk-ig-a8f3k2",
			KeyHash:      "sha256:" + strings.Repeat("a", 64),
			Enabled:      true,
			ConsumerName: "client-a",
		},
	}

	if errs := ValidateConsumerKey(valid); len(errs) != 0 {
		t.Fatalf("ValidateConsumerKey(valid) = %v, want no errors", errs)
	}

	for _, tt := range []struct {
		name   string
		mutate func(*gateway.ConsumerKey)
		field  string
	}{
		{
			name:   "missing prefix",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.KeyPrefix = "" },
		},
		{
			name:   "bad prefix",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.KeyPrefix = "sk-bad" },
		},
		{
			name:   "missing hash",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.KeyHash = "" },
		},
		{
			name:   "uppercase hash rejected",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.KeyHash = "sha256:" + strings.Repeat("A", 64) },
		},
		{
			name:   "missing consumer",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.ConsumerName = "" },
			field:  "spec.consumerName",
		},
		{
			name:   "missing owner reference",
			mutate: func(k *gateway.ConsumerKey) { k.OwnerReferences = nil },
		},
		{
			name:   "empty owner UID",
			mutate: func(k *gateway.ConsumerKey) { k.OwnerReferences[0].UID = "" },
			field:  "metadata.ownerReferences[0].uid",
		},
		{
			name:   "cross namespace consumer reference",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.ConsumerName = "other/client-a" },
			field:  "spec.consumerName",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := valid.DeepCopy()
			tt.mutate(candidate)
			errs := ValidateConsumerKey(candidate)
			if !slices.ContainsFunc(errs, func(err *field.Error) bool {
				return tt.field == "" || err.Field == tt.field
			}) {
				t.Errorf("ValidateConsumerKey(%s) = %v, want validation error for %q", tt.name, errs, tt.field)
			}
		})
	}
}

func TestValidateConsumerKeyUpdateImmutability(t *testing.T) {
	previous := &gateway.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a", Name: "consumerkey-1", ResourceVersion: "3", OwnerReferences: testConsumerKeyOwner(),
		},
		Spec: gateway.ConsumerKeySpec{
			DisplayName:  "旧名称",
			KeyPrefix:    "sk-ig-a8f3k2",
			KeyHash:      "sha256:" + strings.Repeat("a", 64),
			Enabled:      true,
			ConsumerName: "client-a",
		},
	}

	allowed := previous.DeepCopy()
	allowed.Spec.DisplayName = "新名称"
	allowed.Spec.Enabled = false
	if errs := ValidateConsumerKeyUpdate(allowed, previous); len(errs) != 0 {
		t.Fatalf("ValidateConsumerKeyUpdate(mutable fields) = %v, want no errors", errs)
	}

	mutatedConsumer := previous.DeepCopy()
	mutatedConsumer.Spec.ConsumerName = "client-b"
	mutatedConsumer.OwnerReferences[0].Name = "client-b"
	if errs := ValidateConsumerKeyUpdate(mutatedConsumer, previous); len(errs) == 0 {
		t.Error("ValidateConsumerKeyUpdate(consumerName change) = nil, want immutable error")
	}

	reassigned := previous.DeepCopy()
	reassigned.OwnerReferences[0].UID = "replacement-uid"
	if errs := ValidateConsumerKeyUpdate(reassigned, previous); len(errs) == 0 {
		t.Error("ValidateConsumerKeyUpdate(owner UID change) = nil, want immutable error")
	}

	mutatedPrefix := previous.DeepCopy()
	mutatedPrefix.Spec.KeyPrefix = "sk-ig-zzzzzz"
	if errs := ValidateConsumerKeyUpdate(mutatedPrefix, previous); len(errs) == 0 {
		t.Error("ValidateConsumerKeyUpdate(keyPrefix change) = nil, want immutable error")
	}

	mutatedHash := previous.DeepCopy()
	mutatedHash.Spec.KeyHash = "sha256:" + strings.Repeat("b", 64)
	if errs := ValidateConsumerKeyUpdate(mutatedHash, previous); len(errs) == 0 {
		t.Error("ValidateConsumerKeyUpdate(keyHash change) = nil, want immutable error")
	}
}

func testConsumerKeyOwner() []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(),
		Kind:       "Consumer",
		Name:       "client-a",
		UID:        "client-a-uid",
	}}
}
