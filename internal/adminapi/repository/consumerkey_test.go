package repository

import (
	"errors"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestConsumerKeyRepositoryCRUDAndVersionConflict(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	repo := NewConsumerKey(client.GatewayV1alpha1())

	expiresAt := metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	createdAt := metav1.NewTime(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	hash := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	created, err := repo.Create(t.Context(), &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "team-a",
			Name:              "consumerkey-alpha",
			ResourceVersion:   "1",
			CreationTimestamp: createdAt,
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName:   "研发团队",
			KeyPrefix:     "sk-ig-abcdef",
			KeyHash:       hash,
			Enabled:       true,
			AllowedModels: []string{"deepseek-chat"},
			ExpiresAt:     &expiresAt,
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v, want nil", err)
	}

	if created.KeyPrefix != "sk-ig-abcdef" || created.DisplayName != "研发团队" || created.Version != "1" {
		t.Fatalf("Create() = %+v, unexpected metadata", created)
	}

	// 版本不匹配返回 ErrConflict。
	_, err = repo.Update(t.Context(), &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "consumerkey-alpha", ResourceVersion: "stale"},
		Spec:       gatewayv1alpha1.ConsumerKeySpec{DisplayName: "新名称"},
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Update(stale version) error = %v, want ErrConflict", err)
	}

	// 正常更新保留不可变 KeyPrefix 与 KeyHash，可清空 ExpiresAt 与切换 Disabled。
	updated, err := repo.Update(t.Context(), &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "consumerkey-alpha", ResourceVersion: "1"},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName:   "研发团队-已停用",
			KeyPrefix:     "sk-ig-tamper",
			KeyHash:       "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
			Enabled:       false,
			AllowedModels: []string{"deepseek-chat", "gpt-4o"},
			ExpiresAt:     nil,
		},
	})
	if err != nil {
		t.Fatalf("Update() error = %v, want nil", err)
	}

	if !updated.Disabled || updated.ExpiresAt != nil || updated.KeyPrefix != "sk-ig-abcdef" || len(updated.AllowedModels) != 2 {
		t.Fatalf("Update() = %+v, want immutable keyPrefix preserved and mutable fields updated", updated)
	}

	stored, err := client.GatewayV1alpha1().ConsumerKeys("team-a").Get(t.Context(), "consumerkey-alpha", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get stored object: %v", err)
	}

	if stored.Spec.KeyHash != hash || stored.Spec.KeyPrefix != "sk-ig-abcdef" {
		t.Errorf("stored immutable fields mutated: prefix=%q hash=%q", stored.Spec.KeyPrefix, stored.Spec.KeyHash)
	}

	if err := repo.Delete(t.Context(), "team-a", "consumerkey-alpha"); err != nil {
		t.Fatalf("Delete() error = %v, want nil", err)
	}

	if _, err := repo.Get(t.Context(), "team-a", "consumerkey-alpha"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(deleted) error = %v, want ErrNotFound", err)
	}
}

func TestConsumerKeyRepositoryListForwardsContinueCursor(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	client.PrependReactor("list", "consumerkeys", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &gatewayv1alpha1.ConsumerKeyList{
			ListMeta: metav1.ListMeta{Continue: "cursor-next"},
			Items: []gatewayv1alpha1.ConsumerKey{{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "ck-1", ResourceVersion: "5"},
				Spec:       gatewayv1alpha1.ConsumerKeySpec{DisplayName: "Key 1", KeyPrefix: "sk-ig-111111"},
			}},
		}, nil
	})

	repo := NewConsumerKey(client.GatewayV1alpha1())
	page, err := repo.List(t.Context(), ConsumerKeyListParams{Namespace: "team-a", PageSize: 20, PageToken: "cursor-prev"})
	if err != nil {
		t.Fatalf("List() error = %v, want nil", err)
	}

	if page.NextPageToken != "cursor-next" || len(page.Items) != 1 || page.Items[0].KeyPrefix != "sk-ig-111111" {
		t.Errorf("List() = %+v, want cursor-next and one item", page)
	}
}
