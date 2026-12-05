package validation

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateConsumerKey(t *testing.T) {
	valid := &gateway.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "consumerkey-1"},
		Spec: gateway.ConsumerKeySpec{
			DisplayName:   "客服生产密钥",
			KeyPrefix:     "sk-ig-a8f3k2",
			KeyHash:       "sha256:" + strings.Repeat("a", 64),
			Enabled:       true,
			AllowedModels: []string{"deepseek-test", "gpt-4o"},
		},
	}

	if errs := ValidateConsumerKey(valid); len(errs) != 0 {
		t.Fatalf("ValidateConsumerKey(valid) = %v, want no errors", errs)
	}

	for _, tt := range []struct {
		name   string
		mutate func(*gateway.ConsumerKey)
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
			name:   "duplicate allowed models",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.AllowedModels = []string{"m1", "m1"} },
		},
		{
			name:   "blank allowed model",
			mutate: func(k *gateway.ConsumerKey) { k.Spec.AllowedModels = []string{"   "} },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := valid.DeepCopy()
			tt.mutate(candidate)
			if errs := ValidateConsumerKey(candidate); len(errs) == 0 {
				t.Errorf("ValidateConsumerKey(%s) = nil, want validation error", tt.name)
			}
		})
	}
}

func TestValidateConsumerKeyUpdateImmutability(t *testing.T) {
	previous := &gateway.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "consumerkey-1", ResourceVersion: "3"},
		Spec: gateway.ConsumerKeySpec{
			DisplayName: "旧名称",
			KeyPrefix:   "sk-ig-a8f3k2",
			KeyHash:     "sha256:" + strings.Repeat("a", 64),
			Enabled:     true,
		},
	}

	allowed := previous.DeepCopy()
	allowed.Spec.DisplayName = "新名称"
	allowed.Spec.Enabled = false
	allowed.Spec.AllowedModels = []string{"deepseek-test"}
	if errs := ValidateConsumerKeyUpdate(allowed, previous); len(errs) != 0 {
		t.Fatalf("ValidateConsumerKeyUpdate(mutable fields) = %v, want no errors", errs)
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
