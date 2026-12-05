package aiconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

func TestConsumerKeyAuthorizationAndDecisionOrder(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, protectedRule := testResources()
	protectedRule.GetModelRule().RequireConsumerAuth = true

	unavailableRule := proto.CloneOf(protectedRule)
	unavailableRule.Name = "unavailable-rule"
	unavailableRule.GetModelRule().Origin.Name = "unavailable-route"
	unavailableRule.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "broken"},
	}}
	unavailableRule.GetModelRule().Outcome = &aidataplanev1.ModelRule_Unavailable{
		Unavailable: &emptypb.Empty{},
	}

	publicRule := proto.CloneOf(protectedRule)
	publicRule.Name = "public-rule"
	publicRule.GetModelRule().Origin.Name = "public-route"
	publicRule.GetModelRule().RequireConsumerAuth = false
	publicRule.GetModelRule().Matches = []*aidataplanev1.ModelMatch{{
		Condition: &aidataplanev1.ModelMatch_Exact{Exact: "open"},
	}}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	validPlaintext := "sk-ig-valid-team-a-secret"
	otherNSPlaintext := "sk-ig-other-namespace-secret"
	expiredPlaintext := "sk-ig-expired-secret"
	unrestrictedPlaintext := "sk-ig-unrestricted-secret"

	applyTestBatch(t, loader,
		entry, protectedRule, unavailableRule, publicRule,
		testConsumerKey("team-a", "scoped", validPlaintext, []string{"coding"}, now.Add(time.Hour)),
		testConsumerKey("team-b", "other", otherNSPlaintext, nil, time.Time{}),
		testConsumerKey("team-a", "expired", expiredPlaintext, nil, now),
		testConsumerKey("team-a", "all", unrestrictedPlaintext, nil, time.Time{}),
	)

	cfg, ok := loader.Capture()
	if !ok {
		t.Fatal("Capture() = false, want true")
	}

	// 公开路由不校验证书。
	if _, err := cfg.ResolveModelForRequest(8080, "host", "open", nil, now); err != nil {
		t.Fatalf("public route without auth error = %v, want nil", err)
	}

	// 未命中路由返回 404，不触发鉴权。
	if _, err := cfg.ResolveModelForRequest(8080, "host", "unknown", nil, now); !errors.Is(err, ErrModelRouteNotFound) {
		t.Errorf("unmatched model error = %v, want ErrModelRouteNotFound", err)
	}

	// 各类缺失或非法 Authorization Header 均返回 401。
	for _, headers := range [][]string{
		nil,
		{""},
		{"Basic dXNlcjpwYXNz"},
		{"Bearer"},
		{"Bearer   "},
		{"Bearer a b"},
		{"Bearer " + validPlaintext, "Bearer " + validPlaintext},
		{"Bearer sk-ig-unknown"},
		{"Bearer " + otherNSPlaintext},
		{"Bearer " + expiredPlaintext},
	} {
		_, err := cfg.ResolveModelForRequest(8080, "host", "coding", headers, now)
		if !errors.Is(err, ErrConsumerUnauthorized) {
			t.Errorf("ResolveModelForRequest(%v) error = %v, want ErrConsumerUnauthorized", headers, err)
		}

		if err != nil && (strings.Contains(err.Error(), validPlaintext) || strings.Contains(err.Error(), otherNSPlaintext)) {
			t.Errorf("error leaked plaintext key: %v", err)
		}
	}

	// 默认 ResolveModel 对开启鉴权的路由也遵循 fail-closed。
	if _, err := cfg.ResolveModel(8080, "host", "coding"); !errors.Is(err, ErrConsumerUnauthorized) {
		t.Errorf("ResolveModel(protected) error = %v, want ErrConsumerUnauthorized", err)
	}

	// 大小写不敏感的 Bearer 前缀与白名单匹配放行。
	backend, err := cfg.ResolveModelForRequest(8080, "host", "coding", []string{"bearer " + validPlaintext}, now)
	if err != nil {
		t.Fatalf("valid consumer key error = %v, want nil", err)
	}

	if backend.ModelNameOverride != "code-v2" {
		t.Errorf("backend.ModelNameOverride = %q, want code-v2", backend.ModelNameOverride)
	}

	// 后端不可用时，决策顺序仍为 401 -> 403 -> 503。
	if _, err := cfg.ResolveModelForRequest(8080, "host", "broken", nil, now); !errors.Is(err, ErrConsumerUnauthorized) {
		t.Errorf("unavailable route without auth error = %v, want ErrConsumerUnauthorized", err)
	}

	if _, err := cfg.ResolveModelForRequest(8080, "host", "broken", []string{"Bearer " + validPlaintext}, now); !errors.Is(err, ErrConsumerForbidden) {
		t.Errorf("unavailable route disallowed model error = %v, want ErrConsumerForbidden", err)
	}

	if _, err := cfg.ResolveModelForRequest(8080, "host", "broken", []string{"Bearer " + unrestrictedPlaintext}, now); !errors.Is(err, ErrModelBackendUnavailable) {
		t.Errorf("unavailable route authorized key error = %v, want ErrModelBackendUnavailable", err)
	}
}

func TestConsumerKeyDeltaUpdatesAndValidation(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, rule := testResources()
	rule.GetModelRule().RequireConsumerAuth = true
	plaintext := "sk-ig-delta-secret"
	keyResource := testConsumerKey("team-a", "client-a", plaintext, []string{"coding"}, time.Time{})
	applyTestBatch(t, loader, entry, rule, keyResource)
	first, _ := loader.Capture()

	// 相同内容的版本变化不替换视图。
	unchanged := testBatch(t, keyResource)
	unchanged.Resources[0].Version = "v-same"
	if err := loader.apply(unchanged); err != nil {
		t.Fatalf("apply unchanged consumer key: %v", err)
	}

	if current, _ := loader.Capture(); current != first {
		t.Error("unchanged consumer key replaced accepted Config")
	}

	// 更新 ConsumerKey 不重建未变的 Entry 视图。
	updatedKey := testConsumerKey("team-a", "client-a", plaintext, []string{"other"}, time.Time{})
	applyTestBatch(t, loader, updatedKey)
	updated, _ := loader.Capture()
	if updated == first {
		t.Fatal("updated consumer key did not publish a new Config")
	}

	if updated.entries[hostKey{port: 8080, name: "host"}] != first.entries[hostKey{port: 8080, name: "host"}] {
		t.Error("consumer key update rebuilt unrelated entry view")
	}

	if _, err := updated.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer " + plaintext}, time.Now()); !errors.Is(err, ErrConsumerForbidden) {
		t.Errorf("updated allowlist error = %v, want ErrConsumerForbidden", err)
	}

	// 旧快照保持不可变。
	if _, err := first.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer " + plaintext}, time.Now()); err != nil {
		t.Errorf("previous immutable snapshot error = %v, want nil", err)
	}

	// 重复哈希批次被整批拒绝，保留当前有效视图。
	duplicate := testConsumerKey("team-a", "client-dup", plaintext, nil, time.Time{})
	if err := loader.apply(testBatch(t, duplicate)); err == nil {
		t.Fatal("duplicate consumer key hash in same namespace was accepted")
	}

	if current, _ := loader.Capture(); current != updated {
		t.Error("rejected duplicate consumer key batch replaced accepted Config")
	}

	// 空白 allowed_models 条目被拒绝。
	blankModel := testConsumerKey("team-a", "client-blank", "sk-ig-blank", []string{"  "}, time.Time{})
	if err := loader.apply(testBatch(t, blankModel)); err == nil {
		t.Fatal("consumer key with blank allowed_models was accepted")
	}

	// 删除后立即失效。
	removal := testBatch(t)
	removal.RemovedResources = []string{keyResource.Name}
	if err := loader.apply(removal); err != nil {
		t.Fatalf("remove consumer key: %v", err)
	}

	afterRemoval, _ := loader.Capture()
	if _, err := afterRemoval.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer " + plaintext}, time.Now()); !errors.Is(err, ErrConsumerUnauthorized) {
		t.Errorf("removed consumer key error = %v, want ErrConsumerUnauthorized", err)
	}
}

func testConsumerKey(
	namespace, name, plaintext string,
	allowedModels []string,
	expiresAt time.Time,
) *aidataplanev1.Resource {
	sum := sha256.Sum256([]byte(plaintext))
	key := &aidataplanev1.ConsumerKey{
		Namespace:     namespace,
		Name:          name,
		KeyHash:       hex.EncodeToString(sum[:]),
		AllowedModels: allowedModels,
	}
	if !expiresAt.IsZero() {
		key.ExpiresAt = timestamppb.New(expiresAt)
	}

	return &aidataplanev1.Resource{
		Name:    "consumer-key/" + namespace + "/" + name,
		Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: key},
	}
}
