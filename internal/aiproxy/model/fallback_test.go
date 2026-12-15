package model

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func TestCooldownTracker(t *testing.T) {
	tracker := newCooldownTracker()
	key := cooldownKey{targetName: "target-a", upstreamModel: "claude-sonnet-4-5"}
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	// 1. 首次 5xx 仅累计失败次数，尚未进入冷却；第二次连续 5xx 触发默认 30s 冷却。
	if until := tracker.markFailure(key, http.StatusServiceUnavailable, "", base); !until.IsZero() {
		t.Fatalf("first 503 cooldown = %v, want zero", until)
	}

	if tracker.isCooling(key, base) {
		t.Fatal("target cooled after single 503, want still healthy")
	}

	until := tracker.markFailure(key, http.StatusBadGateway, "", base)
	if !until.Equal(base.Add(defaultCooldown)) {
		t.Fatalf("second 5xx cooldown = %v, want %v", until, base.Add(defaultCooldown))
	}

	if !tracker.isCooling(key, base.Add(29*time.Second)) {
		t.Fatal("target should still be cooling before deadline")
	}

	if tracker.isCooling(key, base.Add(30*time.Second)) {
		t.Fatal("target should recover once cooldown elapses")
	}

	// 2. 429 立即进入冷却，并优先遵循 Retry-After（限制在 [1s, 60s]）。
	until = tracker.markFailure(key, http.StatusTooManyRequests, "12", base)
	if !until.Equal(base.Add(12 * time.Second)) {
		t.Fatalf("429 Retry-After=12 cooldown = %v, want +12s", until)
	}

	until = tracker.markFailure(key, http.StatusTooManyRequests, "300", base)
	if !until.Equal(base.Add(maxRetryAfterCooldown)) {
		t.Fatalf("429 Retry-After=300 cooldown = %v, want clamped +60s", until)
	}

	httpDate := base.Add(15 * time.Second).Format(http.TimeFormat)
	until = tracker.markFailure(key, http.StatusTooManyRequests, httpDate, base)
	if !until.Equal(base.Add(15 * time.Second)) {
		t.Fatalf("429 Retry-After HTTP-date cooldown = %v, want +15s", until)
	}

	// 3. 成功后立即清除冷却与失败计数。
	tracker.markSuccess(key)
	if tracker.isCooling(key, base) {
		t.Fatal("markSuccess did not clear cooldown")
	}
}

func TestOrderCandidatesPriorityWeightAndCooldown(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	tracker := newCooldownTracker()
	targets := []xds.ModelBackend{
		{Name: "backup-p1", TargetName: "t-b", Weight: 100, Priority: 1},
		{Name: "primary-a", TargetName: "t-a1", Weight: 70, Priority: 0},
		{Name: "primary-b", TargetName: "t-a2", Weight: 30, Priority: 0},
	}

	// 1. 验证同优先级按权重分流（固定步长遍历 [0..99] 应精确 70/30）。
	counts := map[string]int{}
	for pick := range 100 {
		ordered, minPriority := orderCandidates(targets, "model-x", tracker, now, func(int) int { return pick })
		if minPriority != 0 {
			t.Fatalf("minPriority = %d, want 0", minPriority)
		}

		if len(ordered) != 3 || ordered[2].Name != "backup-p1" {
			t.Fatalf("ordered = %+v, want backup-p1 last when P0 healthy", ordered)
		}

		counts[ordered[0].Name]++
	}

	if counts["primary-a"] != 70 || counts["primary-b"] != 30 {
		t.Errorf("weighted picks = %v, want primary-a=70 primary-b=30", counts)
	}

	// 2. 主层全部冷却时，健康的备层（P1）必须排在冷却中的主层（P0）之前。
	tracker.markFailure(cooldownKey{targetName: "t-a1", upstreamModel: "model-x"}, http.StatusTooManyRequests, "30", now)
	tracker.markFailure(cooldownKey{targetName: "t-a2", upstreamModel: "model-x"}, http.StatusTooManyRequests, "30", now)

	ordered, minPriority := orderCandidates(targets, "model-x", tracker, now, func(int) int { return 0 })
	if minPriority != 0 || ordered[0].Name != "backup-p1" {
		t.Fatalf("ordered when P0 cooling = %+v (minPriority=%d), want backup-p1 first", ordered, minPriority)
	}

	// 3. 全部候选都冷却时，按优先级保底放行（P0 仍先于 P1）。
	tracker.markFailure(cooldownKey{targetName: "t-b", upstreamModel: "model-x"}, http.StatusTooManyRequests, "30", now)
	ordered, _ = orderCandidates(targets, "model-x", tracker, now, func(int) int { return 0 })
	if ordered[0].Priority != 0 || ordered[2].Name != "backup-p1" {
		t.Fatalf("ordered when all cooling = %+v, want P0 fail-open before P1", ordered)
	}
}

func TestProxyCrossProtocolFallbackAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var primaryHits, backupHits atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.Header.Get(aidataplane.TargetHeader) {
			case "target-primary-anthropic":
				primaryHits.Add(1)

				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Content-Type": {"application/json"}, "Retry-After": {"20"}},
					Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"rate_limit_error","message":"overloaded"}}`)),
				}, nil
			case "target-backup-openai":
				backupHits.Add(1)
				body, _ := io.ReadAll(req.Body)
				if !strings.Contains(string(body), `"model":"deepseek-reasoner"`) {
					t.Errorf("backup request body = %s, want rewritten model deepseek-reasoner", string(body))
				}

				sse := strings.Join([]string{
					`data: {"id":"chatcmpl-fb","object":"chat.completion.chunk","created":1,"model":"deepseek-reasoner","choices":[{"index":0,"delta":{"role":"assistant","content":"fallback ok"},"finish_reason":null}]}`,
					``,
					`data: {"id":"chatcmpl-fb","object":"chat.completion.chunk","created":1,"model":"deepseek-reasoner","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`,
					``,
					`data: [DONE]`,
					``,
				}, "\n")

				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			default:
				return nil, errors.New("unexpected target " + req.Header.Get(aidataplane.TargetHeader))
			}
		})

		reporter := &fakeAccessLogReporter{}
		proxy := newMultiTargetTestProxy(t, transport, reporter, []*aidataplanev1.ModelTarget{
			{
				BindingName:        "team-a/anthropic-primary",
				Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC, Prefix: "/v1"},
				ModelNameOverride:  "claude-opus-4-1",
				NetworkBackendName: "team-a/anthropic-net",
				TargetName:         "target-primary-anthropic",
				Weight:             100,
				Priority:           0,
			},
			{
				BindingName:        "team-a/deepseek-backup",
				Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
				ModelNameOverride:  "deepseek-reasoner",
				NetworkBackendName: "team-a/deepseek-net",
				TargetName:         "target-backup-openai",
				Weight:             100,
				Priority:           1,
			},
		})
		now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
		proxy.now = func() time.Time { return now }

		// 1. 首次请求：Anthropic 主上游 429 -> 跨协议自动降级到 OpenAI SSE 并翻译回 Anthropic SSE。
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath,
			`{"model":"coding-best","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		req.Header.Set("X-Request-ID", "11111111-1111-1111-1111-111111111111")
		req.Header.Set(accesslog.StartTimeHeader, now.Format(time.RFC3339Nano))

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("first fallback status = %d, body = %s, want 200", rec.Code, rec.Body.String())
		}

		if rec.Header().Get(headerIngateFallback) != "true" || rec.Header().Get(headerIngateAttempts) != "2" {
			t.Errorf("fallback headers = (%q, %q), want (true, 2)", rec.Header().Get(headerIngateFallback), rec.Header().Get(headerIngateAttempts))
		}

		if !strings.Contains(rec.Body.String(), "event: message_start") || !strings.Contains(rec.Body.String(), "fallback ok") {
			t.Errorf("translated Anthropic SSE body missing expected events: %s", rec.Body.String())
		}

		if primaryHits.Load() != 1 || backupHits.Load() != 1 {
			t.Fatalf("hits = primary:%d backup:%d, want 1/1", primaryHits.Load(), backupHits.Load())
		}

		if reporter.event == nil || !reporter.event.Fallback || reporter.event.AttemptCount != 2 ||
			reporter.event.BackendName != "team-a/deepseek-backup" || reporter.event.UpstreamModel != "deepseek-reasoner" {
			t.Errorf("ALS event = %+v, want fallback=true attempts=2 backend=deepseek-backup", reporter.event)
		}

		// 2. 冷却期内第二次请求：直接绕过主上游命中备层，仍标 X-Ingate-Fallback: true（无 Attempts 头，ALS attempt_count=1）。
		now = now.Add(5 * time.Second)
		req2 := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath,
			`{"model":"coding-best","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi again"}]}`)
		req2.Header.Set("X-Request-ID", "22222222-2222-2222-2222-222222222222")
		req2.Header.Set(accesslog.StartTimeHeader, now.Format(time.RFC3339Nano))

		rec2 := httptest.NewRecorder()
		proxy.ServeHTTP(rec2, req2)

		if rec2.Code != http.StatusOK {
			t.Fatalf("cooldown-skip status = %d, want 200", rec2.Code)
		}

		if primaryHits.Load() != 1 || backupHits.Load() != 2 {
			t.Fatalf("hits during cooldown = primary:%d backup:%d, want 1/2 (primary skipped)", primaryHits.Load(), backupHits.Load())
		}

		if rec2.Header().Get(headerIngateFallback) != "true" || rec2.Header().Get(headerIngateAttempts) != "" {
			t.Errorf("cooldown-skip headers = (%q, %q), want (true, empty)", rec2.Header().Get(headerIngateFallback), rec2.Header().Get(headerIngateAttempts))
		}

		if reporter.event == nil || !reporter.event.Fallback || reporter.event.AttemptCount != 1 {
			t.Errorf("second ALS event = %+v, want fallback=true attempts=1", reporter.event)
		}
	})
}

func TestProxyDoesNotFallbackOnClientErrorOrCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var primaryHits, backupHits atomic.Int32
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.Header.Get(aidataplane.TargetHeader) {
			case "target-primary":
				primaryHits.Add(1)
				if req.Context().Err() != nil {
					return nil, req.Context().Err()
				}

				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"invalid prompt"}}`)),
				}, nil
			case "target-backup":
				backupHits.Add(1)

				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"id":"ok"}`)),
				}, nil
			default:
				return nil, errors.New("unexpected target")
			}
		})

		proxy := newMultiTargetTestProxy(t, transport, nil, []*aidataplanev1.ModelTarget{
			{
				BindingName:        "team-a/primary",
				Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
				NetworkBackendName: "team-a/net-1",
				TargetName:         "target-primary",
				Weight:             1,
				Priority:           0,
			},
			{
				BindingName:        "team-a/backup",
				Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
				NetworkBackendName: "team-a/net-2",
				TargetName:         "target-backup",
				Weight:             1,
				Priority:           1,
			},
		})

		// 1. 400 客户端错误直接透传，不触发 Fallback。
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath,
			`{"model":"coding-best","messages":[{"role":"user","content":"bad"}]}`)

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest || backupHits.Load() != 0 || rec.Header().Get(headerIngateFallback) != "" {
			t.Fatalf("400 response = (code=%d, backupHits=%d, fallback=%q), want (400, 0, empty)",
				rec.Code, backupHits.Load(), rec.Header().Get(headerIngateFallback))
		}

		// 2. 客户端取消上下文不触发 Fallback。
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		reqCanceled := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath,
			`{"model":"coding-best","messages":[{"role":"user","content":"cancel"}]}`).WithContext(ctx)

		recCanceled := httptest.NewRecorder()
		proxy.ServeHTTP(recCanceled, reqCanceled)

		if backupHits.Load() != 0 {
			t.Fatalf("canceled request triggered backupHits = %d, want 0", backupHits.Load())
		}
	})
}

func newMultiTargetTestProxy(
	t *testing.T,
	transport http.RoundTripper,
	reporter AccessLogReporter,
	targets []*aidataplanev1.ModelTarget,
) *Proxy {
	t.Helper()

	origin := &aidataplanev1.Origin{
		Namespace:    "team-a",
		Name:         "models",
		CreationTime: timestamppb.New(time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)),
	}
	resources := []*aidataplanev1.Resource{
		{
			Name: "entry/8080/" + testEntryHost,
			Payload: &aidataplanev1.Resource_Entry{Entry: &aidataplanev1.Entry{
				Port:     8080,
				HostName: testEntryHost,
			}},
		},
		{
			Name: "model/team-a/models/rule/0",
			Payload: &aidataplanev1.Resource_ModelRule{ModelRule: &aidataplanev1.ModelRule{
				EntryRefs: []*aidataplanev1.EntryReference{{Port: 8080, HostName: testEntryHost}},
				Origin:    origin,
				RuleIndex: 0,
				Matches:   []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_Exact{Exact: "coding-best"}}},
				Outcome:   &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{Targets: targets}},
			}},
		},
	}

	proxy, source := newTestProxy(t, transport, 1<<20, reporter, fixtureConfig(t))
	source.PublishResources(t, resources)
	synctest.Wait()

	return proxy
}
