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
		testConsumerKey("team-a", "scoped", validPlaintext, "client-a", now.Add(time.Hour)),
		testModelAuthorization("team-a", "coding", "client-a", "coding"),
		testConsumerKey("team-b", "other", otherNSPlaintext, "client-a", time.Time{}),
		testConsumerKey("team-a", "expired", expiredPlaintext, "client-a", now),
		testConsumerKey("team-a", "broken-key", unrestrictedPlaintext, "broken-client", time.Time{}),
		testModelAuthorization("team-a", "unavailable-route", "broken-client"),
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
	keyResource := testConsumerKey("team-a", "key-old", plaintext, "client-a", time.Time{})
	grant := testModelAuthorization("team-a", "coding", "client-a", "coding")
	applyTestBatch(t, loader, entry, rule, keyResource, grant)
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

	// 调整授权独立发布，不重建模型入口或替换密钥索引。
	updatedGrant := testModelAuthorization("team-a", "coding", "client-a", "other")
	applyTestBatch(t, loader, updatedGrant)
	updated, _ := loader.Capture()
	if updated == first {
		t.Fatal("updated route authorization did not publish a new Config")
	}

	if updated.entries[hostKey{port: 8080, name: "host"}] != first.entries[hostKey{port: 8080, name: "host"}] {
		t.Error("route authorization update rebuilt unrelated entry view")
	}

	if _, err := updated.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer " + plaintext}, time.Now()); !errors.Is(err, ErrConsumerForbidden) {
		t.Errorf("updated allowlist error = %v, want ErrConsumerForbidden", err)
	}

	// 旧快照保持不可变。
	if _, err := first.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer " + plaintext}, time.Now()); err != nil {
		t.Errorf("previous immutable snapshot error = %v, want nil", err)
	}

	// 重复哈希批次被整批拒绝，保留当前有效视图。
	duplicate := testConsumerKey("team-a", "key-dup", plaintext, "client-a", time.Time{})
	if err := loader.apply(testBatch(t, duplicate)); err == nil {
		t.Fatal("duplicate consumer key hash in same namespace was accepted")
	}

	if current, _ := loader.Capture(); current != updated {
		t.Error("rejected duplicate consumer key batch replaced accepted Config")
	}

	// 长度或编码错误的摘要都不能进入密钥索引。
	for _, hash := range []string{"aa", strings.Repeat("a", 66), strings.Repeat("z", 64)} {
		corrupt := testConsumerKey("team-a", "key-corrupt", plaintext, "client-a", time.Time{})
		corrupt.GetConsumerKey().KeyHash = hash
		if err := loader.apply(testBatch(t, corrupt)); err == nil {
			t.Fatalf("consumer key with invalid digest %q was accepted", hash)
		}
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
	consumerName string,
	expiresAt time.Time,
) *aidataplanev1.Resource {
	sum := sha256.Sum256([]byte(plaintext))
	key := &aidataplanev1.ConsumerKey{
		Namespace:    namespace,
		Name:         name,
		KeyHash:      hex.EncodeToString(sum[:]),
		ConsumerName: consumerName,
	}
	if !expiresAt.IsZero() {
		key.ExpiresAt = timestamppb.New(expiresAt)
	}

	return &aidataplanev1.Resource{
		Name:    "consumer-key/" + namespace + "/" + name,
		Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: key},
	}
}

func TestConsumerKeyRotationAndSameModelRouteIsolation(t *testing.T) {
	loader := NewLoader(nil, "test", slog.Default())
	entry, allowedRule := testResources()
	allowedRule.GetModelRule().RequireConsumerAuth = true

	otherEntry := proto.CloneOf(entry)
	otherEntry.Name = "other-entry"
	otherEntry.GetEntry().Port = 8081
	otherRule := proto.CloneOf(allowedRule)
	otherRule.Name = "other-rule"
	otherRule.GetModelRule().Origin.Name = "other-route"
	otherRule.GetModelRule().EntryRefs[0].Port = 8081

	oldKey := testConsumerKey("team-a", "old", "old-key", "client-a", time.Time{})
	newKey := testConsumerKey("team-a", "new", "new-key", "client-a", time.Time{})
	grant := testModelAuthorization("team-a", "coding", "client-a")
	applyTestBatch(t, loader, entry, allowedRule, otherEntry, otherRule, oldKey, grant)
	applyTestBatch(t, loader, newKey)

	config, _ := loader.Capture()
	for _, token := range []string{"Bearer old-key", "Bearer new-key"} {
		if _, err := config.ResolveModelForRequest(8080, "host", "coding", []string{token}, time.Now()); err != nil {
			t.Fatalf("authorized route with either key: %v", err)
		}

		if _, err := config.ResolveModelForRequest(8081, "host", "coding", []string{token}, time.Now()); !errors.Is(err, ErrConsumerForbidden) {
			t.Fatalf("same model on ungranted route error = %v, want ErrConsumerForbidden", err)
		}
	}

	removal := testBatch(t)
	removal.RemovedResources = []string{oldKey.Name}
	if err := loader.apply(removal); err != nil {
		t.Fatalf("remove old key: %v", err)
	}

	config, _ = loader.Capture()
	if _, err := config.ResolveModelForRequest(8080, "host", "coding", []string{"Bearer new-key"}, time.Now()); err != nil {
		t.Fatalf("new key lost permission after old key removal: %v", err)
	}
}

func testModelAuthorization(namespace, routeName, consumerName string, models ...string) *aidataplanev1.Resource {
	return &aidataplanev1.Resource{
		Name: "model-authorization/" + namespace + "/" + routeName,
		Payload: &aidataplanev1.Resource_ModelRouteAuthorization{
			ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
				Namespace: namespace,
				RouteName: routeName,
				Grants:    []*aidataplanev1.ModelRouteGrant{{ConsumerName: consumerName, Models: models}},
			},
		},
	}
}
