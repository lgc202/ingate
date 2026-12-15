package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

func TestProxyAnthropicNativeMessagesAndUsage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-claude-code-key"
		const upstreamAPIKey = "sk-ant-upstream-secret"

		var seenVersion, seenBeta, seenUpstreamKey, seenModel string
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/v1/messages" {
				t.Errorf("outbound path = %q, want /v1/messages", r.URL.Path)
			}

			seenVersion = r.Header.Get("anthropic-version")
			seenBeta = r.Header.Get("anthropic-beta")
			seenUpstreamKey = r.Header.Get("x-api-key")
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Errorf("leaked client headers: auth=%q cookie=%q", r.Header.Get("Authorization"), r.Header.Get("Cookie"))
			}

			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("Decode(outbound body) error = %v", err)
			}

			seenModel, _ = body["model"].(string)

			if body["stream"] == true {
				sse := strings.Join([]string{
					"event: message_start",
					`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-6","usage":{"input_tokens":100,"cache_creation_input_tokens":50,"cache_read_input_tokens":20,"output_tokens":1}}}`,
					"",
					"event: content_block_delta",
					`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
					"",
					"event: message_delta",
					`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":45}}`,
					"",
					"event: message_stop",
					`data: {"type":"message_stop"}`,
					"",
					"",
				}, "\n")

				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"msg_0","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"cache_creation_input_tokens":5,"cache_read_input_tokens":3,"output_tokens":7}}`,
				)),
			}, nil
		})

		svc := &fakeRateLimitService{reply: &policyv1.CheckLimitsReply{Allowed: true}}
		reporter := &fakeAccessLogReporter{}
		proxy := newAnthropicTestProxy(t, consumerRawKey, upstreamAPIKey, transport, reporter, svc)

		// 1. x-api-key 鉴权 + 透传 anthropic-version / anthropic-beta + 流式缓存用量汇总。
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath, `{"model":"claude","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		req.Header.Set("x-api-key", consumerRawKey)
		req.Header.Set("anthropic-version", "2024-01-01")
		req.Header.Set("anthropic-beta", "prompt-caching-2024-07-31")
		req.Header.Set("Cookie", "session=secret")
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555501")
		req.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /v1/messages (x-api-key SSE) status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}

		if seenVersion != "2024-01-01" || seenBeta != "prompt-caching-2024-07-31" || seenUpstreamKey != upstreamAPIKey || seenModel != "claude-sonnet-4-6" {
			t.Errorf("outbound headers/model = (%q, %q, %q, %q)", seenVersion, seenBeta, seenUpstreamKey, seenModel)
		}

		if reporter.event == nil || reporter.event.InputTokens == nil || *reporter.event.InputTokens != 170 ||
			reporter.event.OutputTokens == nil || *reporter.event.OutputTokens != 45 {
			t.Fatalf("ALS SSE usage = %+v, want input=170 (100+50+20) output=45", reporter.event)
		}

		if len(svc.recordCalls) != 1 || svc.recordCalls[0].GetTokens() != 215 {
			t.Fatalf("RecordTokens SSE calls = %+v, want 1 call with 215 tokens", svc.recordCalls)
		}

		// 2. Authorization: Bearer 鉴权 + 缺省 anthropic-version + 非流式 JSON 用量。
		reqJSON := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath, `{"model":"claude","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
		reqJSON.Header.Set("Authorization", "Bearer "+consumerRawKey)
		reqJSON.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555502")
		reqJSON.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))

		recJSON := httptest.NewRecorder()
		proxy.ServeHTTP(recJSON, reqJSON)
		if recJSON.Code != http.StatusOK {
			t.Fatalf("POST /v1/messages (Bearer JSON) status = %d body = %s, want 200", recJSON.Code, recJSON.Body.String())
		}

		if seenVersion != anthropic.DefaultVersion {
			t.Errorf("default anthropic-version = %q, want %q", seenVersion, anthropic.DefaultVersion)
		}

		if reporter.event == nil || reporter.event.InputTokens == nil || *reporter.event.InputTokens != 18 ||
			reporter.event.OutputTokens == nil || *reporter.event.OutputTokens != 7 {
			t.Fatalf("ALS JSON usage = %+v, want input=18 output=7", reporter.event)
		}

		if len(svc.recordCalls) != 2 || svc.recordCalls[1].GetTokens() != 25 {
			t.Fatalf("RecordTokens JSON calls = %+v, want 2nd call with 25 tokens", svc.recordCalls)
		}

		// 3. 错误凭据返回 Anthropic 错误格式。
		badReq := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath, `{"model":"claude","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
		badReq.Header.Set("x-api-key", "wrong-key")
		badRec := httptest.NewRecorder()
		proxy.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnauthorized {
			t.Fatalf("invalid x-api-key status = %d, want 401", badRec.Code)
		}

		var antErr anthropic.ErrorResponse
		if err := json.Unmarshal(badRec.Body.Bytes(), &antErr); err != nil {
			t.Fatalf("Unmarshal(anthropic error) error = %v", err)
		}

		if antErr.Type != "error" || antErr.Error.Type != "authentication_error" {
			t.Errorf("anthropic error = %+v, want type=error error.type=authentication_error", antErr)
		}

		// 4. 非 POST 方法返回 405 与 Anthropic 错误格式。
		getReq := newTrustedRequest(http.MethodGet, aidataplane.ModelMessagesPath, "")
		getRec := httptest.NewRecorder()
		proxy.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusMethodNotAllowed || getRec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("GET /v1/messages = %d Allow=%q, want 405 POST", getRec.Code, getRec.Header().Get("Allow"))
		}
	})
}

func TestProxyChatCompletionsTranslatedToAnthropicJSONAndTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-openai-client-key"
		const upstreamAPIKey = "sk-ant-upstream"

		var gotAnthropic anthropic.MessageRequest
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/v1/messages" {
				t.Errorf("translated outbound path = %q, want /v1/messages", r.URL.Path)
			}

			if r.Header.Get("anthropic-version") != anthropic.DefaultVersion || r.Header.Get("x-api-key") != upstreamAPIKey {
				t.Errorf("translated headers = version:%q key:%q", r.Header.Get("anthropic-version"), r.Header.Get("x-api-key"))
			}

			if err := json.NewDecoder(r.Body).Decode(&gotAnthropic); err != nil {
				t.Fatalf("Decode(translated request) error = %v", err)
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"msg_tool","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"thinking","thinking":"need weather"},{"type":"text","text":"Checking now."},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Tokyo"}}],"stop_reason":"tool_use","usage":{"input_tokens":30,"cache_read_input_tokens":10,"output_tokens":20}}`,
				)),
			}, nil
		})

		svc := &fakeRateLimitService{reply: &policyv1.CheckLimitsReply{Allowed: true}}
		reporter := &fakeAccessLogReporter{}
		proxy := newAnthropicTestProxy(t, consumerRawKey, upstreamAPIKey, transport, reporter, svc)

		reqBody := `{
			"model": "claude",
			"messages": [
				{"role": "system", "content": "Be brief."},
				{"role": "user", "content": [{"type": "text", "text": "Look:"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA"}}]},
				{"role": "assistant", "content": "Calling tool", "tool_calls": [{"id": "call_0", "type": "function", "function": {"name": "ping", "arguments": "{\"host\":\"a\"}"}}]},
				{"role": "tool", "tool_call_id": "call_0", "content": "pong"},
				{"role": "tool", "tool_call_id": "call_1", "content": "ok"}
			],
			"stop": "DONE",
			"tools": [{"type": "function", "function": {"name": "get_weather", "description": "Fetch weather", "parameters": {"type": "object", "properties": {"city": {"type": "string"}}}}}],
			"tool_choice": "required"
		}`
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, reqBody)
		req.Header.Set("Authorization", "Bearer "+consumerRawKey)
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555503")
		req.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("translated Chat Completions status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}

		if gotAnthropic.Model != "claude-sonnet-4-6" || gotAnthropic.MaxTokens != anthropic.DefaultMaxTokens {
			t.Errorf("translated model/max_tokens = (%q, %d), want (claude-sonnet-4-6, %d)", gotAnthropic.Model, gotAnthropic.MaxTokens, anthropic.DefaultMaxTokens)
		}

		if len(gotAnthropic.System) != 1 || gotAnthropic.System[0].Text != "Be brief." {
			t.Errorf("translated system = %+v, want single Be brief. block", gotAnthropic.System)
		}

		if len(gotAnthropic.Messages) != 3 || gotAnthropic.Messages[2].Role != "user" || len(gotAnthropic.Messages[2].Content) != 2 {
			t.Fatalf("translated messages = %+v, want 3 messages with 2 merged tool_result blocks", gotAnthropic.Messages)
		}

		if gotAnthropic.Messages[0].Content[1].Image == nil || gotAnthropic.Messages[0].Content[1].Image.Source.MediaType != "image/png" {
			t.Errorf("translated image block = %+v, want base64 image/png", gotAnthropic.Messages[0].Content[1])
		}

		if gotAnthropic.ToolChoice == nil || gotAnthropic.ToolChoice.Type != "any" {
			t.Errorf("translated tool_choice = %+v, want type=any", gotAnthropic.ToolChoice)
		}

		if diff := cmp.Diff([]string{"DONE"}, gotAnthropic.StopSequences); diff != "" {
			t.Errorf("stop_sequences mismatch (-want +got):\n%s", diff)
		}

		var gotResp openai.ChatResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &gotResp); err != nil {
			t.Fatalf("Unmarshal(translated response) error = %v", err)
		}

		if gotResp.Object != "chat.completion" || len(gotResp.Choices) != 1 {
			t.Fatalf("translated response = %+v, want chat.completion with 1 choice", gotResp)
		}

		choice := gotResp.Choices[0]
		if choice.FinishReason != "tool_calls" || choice.Message.Content == nil || *choice.Message.Content != "Checking now." ||
			choice.Message.ReasoningContent != "need weather" || len(choice.Message.ToolCalls) != 1 ||
			choice.Message.ToolCalls[0].Function.Name != "get_weather" ||
			choice.Message.ToolCalls[0].Function.Arguments != `{"city":"Tokyo"}` {
			t.Errorf("translated choice = %+v", choice)
		}

		if gotResp.Usage == nil || gotResp.Usage.PromptTokens == nil || *gotResp.Usage.PromptTokens != 40 ||
			gotResp.Usage.CompletionTokens == nil || *gotResp.Usage.CompletionTokens != 20 ||
			gotResp.Usage.TotalTokens == nil || *gotResp.Usage.TotalTokens != 60 {
			t.Errorf("translated usage = %+v, want prompt=40 completion=20 total=60", gotResp.Usage)
		}

		if len(svc.recordCalls) != 1 || svc.recordCalls[0].GetTokens() != 60 {
			t.Errorf("RecordTokens = %+v, want 60 tokens", svc.recordCalls)
		}
	})
}

func TestProxyChatCompletionsTranslatedToAnthropicSSE(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-openai-sse-key"

		transport := roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			sse := strings.Join([]string{
				"event: message_start",
				`data: {"type":"message_start","message":{"id":"msg_sse","model":"claude-sonnet-4-6","usage":{"input_tokens":12,"cache_read_input_tokens":8,"output_tokens":0}}}`,
				"",
				"event: content_block_start",
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				"",
				"event: content_block_delta",
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step1"}}`,
				"",
				"event: content_block_delta",
				`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hello"}}`,
				"",
				"event: content_block_start",
				`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_9","name":"lookup","input":{}}}`,
				"",
				"event: content_block_delta",
				`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"q\":\"go\"}"}}`,
				"",
				"event: message_delta",
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":15}}`,
				"",
				"event: message_stop",
				`data: {"type":"message_stop"}`,
				"",
				"",
			}, "\n")

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		})

		svc := &fakeRateLimitService{reply: &policyv1.CheckLimitsReply{Allowed: true}}
		reporter := &fakeAccessLogReporter{}
		proxy := newAnthropicTestProxy(t, consumerRawKey, "sk-ant-key", transport, reporter, svc)

		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath,
			`{"model":"claude","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`)
		req.Header.Set("Authorization", "Bearer "+consumerRawKey)
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555504")
		req.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("translated SSE status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}

		body := rec.Body.String()
		for _, want := range []string{
			`"role":"assistant"`,
			`"reasoning_content":"step1"`,
			`"content":"Hello"`,
			`"name":"lookup"`,
			`"arguments":"{\"q\":\"go\"}"`,
			`"finish_reason":"tool_calls"`,
			`"prompt_tokens":20,"completion_tokens":15,"total_tokens":35`,
			"data: [DONE]\n\n",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("translated SSE missing %q in:\n%s", want, body)
			}
		}

		if reporter.event == nil || reporter.event.InputTokens == nil || *reporter.event.InputTokens != 20 ||
			reporter.event.OutputTokens == nil || *reporter.event.OutputTokens != 15 {
			t.Errorf("ALS translated SSE usage = %+v, want input=20 output=15", reporter.event)
		}

		if len(svc.recordCalls) != 1 || svc.recordCalls[0].GetTokens() != 35 {
			t.Errorf("RecordTokens translated SSE = %+v, want 35 tokens", svc.recordCalls)
		}
	})
}

func TestProxyMessagesTranslatedToOpenAIBackend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-claude-to-openai-key"
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf("reverse translated outbound path = %q, want /v1/chat/completions", r.URL.Path)
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl-rev","object":"chat.completion","model":"gpt","choices":[{"index":0,"message":{"role":"assistant","content":"from openai"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":9,"total_tokens":20}}`,
				)),
			}, nil
		})

		svc := &fakeRateLimitService{reply: &policyv1.CheckLimitsReply{Allowed: true}}
		reporter := &fakeAccessLogReporter{}
		proxy := newAnthropicTestProxy(t, consumerRawKey, "sk-ant-key", transport, reporter, svc)

		req := newTrustedRequest(http.MethodPost, aidataplane.ModelMessagesPath, `{"model":"gpt","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
		req.Header.Set("x-api-key", consumerRawKey)
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555505")
		req.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))

		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /v1/messages -> OpenAI status = %d body = %s, want 200", rec.Code, rec.Body.String())
		}

		var got anthropic.MessageResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("Unmarshal(Anthropic MessageResponse) error = %v", err)
		}

		if got.Type != "message" || len(got.Content) != 1 || got.Content[0].Text == nil || got.Content[0].Text.Text != "from openai" {
			t.Errorf("reverse translated body = %+v", got)
		}

		if reporter.event == nil || reporter.event.InputTokens == nil || *reporter.event.InputTokens != 11 ||
			reporter.event.OutputTokens == nil || *reporter.event.OutputTokens != 9 {
			t.Errorf("ALS reverse usage = %+v, want 11/9", reporter.event)
		}

		if len(svc.recordCalls) != 1 || svc.recordCalls[0].GetTokens() != 20 {
			t.Errorf("RecordTokens reverse = %+v, want 20", svc.recordCalls)
		}
	})
}

func TestProxyRejectsUnsupportedProtocolOperationsAndListsWithAPIKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-op-check-key"
		proxy := newAnthropicTestProxy(t, consumerRawKey, "sk-ant-key", roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			t.Fatal("upstream should not be called for unsupported schema/operation pair")
			return nil, nil
		}), nil, nil)

		// /v1/responses -> Anthropic 后端应返回 400 (OpenAI 错误格式)。
		reqResp := newTrustedRequest(http.MethodPost, aidataplane.ModelResponsesPath, `{"model":"claude","input":"hi"}`)
		reqResp.Header.Set("Authorization", "Bearer "+consumerRawKey)
		recResp := httptest.NewRecorder()
		proxy.ServeHTTP(recResp, reqResp)
		if recResp.Code != http.StatusBadRequest || !strings.Contains(recResp.Body.String(), "MODEL_OPERATION_UNSUPPORTED") {
			t.Errorf("POST /v1/responses -> Anthropic = %d %s, want 400 MODEL_OPERATION_UNSUPPORTED", recResp.Code, recResp.Body.String())
		}

		// /v1/models 支持 x-api-key 鉴权（便于 Anthropic SDK 列出模型）。
		listReq := newTrustedRequest(http.MethodGet, aidataplane.ModelListPath, "")
		listReq.Header.Set("x-api-key", consumerRawKey)
		listRec := httptest.NewRecorder()
		proxy.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"claude"`) {
			t.Errorf("GET /v1/models (x-api-key) = %d %s, want 200 containing claude", listRec.Code, listRec.Body.String())
		}
	})
}

func TestProxyChatCompletionsTranslatesAnthropicUpstreamError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const consumerRawKey = "ingate-err-key"
		transport := roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"type":"error","error":{"type":"rate_limit_error","message":"upstream quota exceeded"}}`,
				)),
			}, nil
		})

		proxy := newAnthropicTestProxy(t, consumerRawKey, "sk-ant-key", transport, nil, nil)
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"claude","messages":[{"role":"user","content":"hi"}]}`)
		req.Header.Set("Authorization", "Bearer "+consumerRawKey)
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("translated error status = %d, want 429", rec.Code)
		}

		var got ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("Unmarshal(translated OpenAI error) error = %v", err)
		}

		if got.Error.Type != "rate_limit_error" || got.Error.Message != "upstream quota exceeded" {
			t.Errorf("translated error = %+v, want rate_limit_error / upstream quota exceeded", got.Error)
		}
	})
}

func newAnthropicTestProxy(
	t *testing.T,
	consumerRawKey, upstreamAPIKey string,
	transport http.RoundTripper,
	reporter AccessLogReporter,
	rlSvc *fakeRateLimitService,
) *Proxy {
	t.Helper()

	digest := sha256.Sum256([]byte(consumerRawKey))
	origin := &aidataplanev1.Origin{
		Namespace:    "team-a",
		Name:         "models",
		CreationTime: timestamppb.New(time.Unix(100, 0)),
	}
	var rateLimitCfg *aidataplanev1.RateLimitConfig
	if rlSvc != nil {
		rateLimitCfg = &aidataplanev1.RateLimitConfig{
			FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN,
			Rules: []*aidataplanev1.RateLimitRule{{
				Name:   "tpm",
				Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS,
				Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
				Limit:  100000,
			}},
		}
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
			Name:    "authentication/team-a/anthropic-key",
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{ApiKey: upstreamAPIKey}},
		},
		{
			Name: "consumer-key/team-a/dev-key",
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
				Namespace:    "team-a",
				Name:         "dev-key",
				KeyHash:      hex.EncodeToString(digest[:]),
				ConsumerName: "dev",
				ConsumerUid:  "uid-dev",
			}},
		},
		{
			Name: "model-authorization/team-a/models",
			Payload: &aidataplanev1.Resource_ModelRouteAuthorization{ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
				Namespace: "team-a",
				RouteName: "models",
				Grants:    []*aidataplanev1.ModelRouteGrant{{ConsumerName: "dev"}},
			}},
		},
		{
			Name: "model/team-a/models/rule/0",
			Payload: &aidataplanev1.Resource_ModelRule{ModelRule: &aidataplanev1.ModelRule{
				EntryRefs:           []*aidataplanev1.EntryReference{{Port: 8080, HostName: testEntryHost}},
				Origin:              origin,
				RuleIndex:           0,
				RequireConsumerAuth: true,
				RateLimit:           rateLimitCfg,
				Matches:             []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_Exact{Exact: "claude"}}},
				Outcome: &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{Targets: []*aidataplanev1.ModelTarget{{
					BindingName:          "team-a/anthropic",
					Schema:               &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC, Prefix: "/v1"},
					ModelNameOverride:    "claude-sonnet-4-6",
					NetworkBackendName:   "team-a/anthropic-net",
					TargetName:           "target-anthropic",
					AuthenticationRef:    "authentication/team-a/anthropic-key",
					AuthenticationHeader: "x-api-key",
					AuthenticationPrefix: "",
					Weight:               1,
				}}}},
			}},
		},
		{
			Name: "model/team-a/models/rule/1",
			Payload: &aidataplanev1.Resource_ModelRule{ModelRule: &aidataplanev1.ModelRule{
				EntryRefs:           []*aidataplanev1.EntryReference{{Port: 8080, HostName: testEntryHost}},
				Origin:              origin,
				RuleIndex:           1,
				RequireConsumerAuth: true,
				RateLimit:           rateLimitCfg,
				Matches:             []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_Exact{Exact: "gpt"}}},
				Outcome: &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{Targets: []*aidataplanev1.ModelTarget{{
					BindingName:        "team-a/openai",
					Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
					NetworkBackendName: "team-a/openai-net",
					TargetName:         "target-openai",
					Weight:             1,
				}}}},
			}},
		},
	}

	proxy, source := newTestProxy(t, transport, 1<<20, reporter, fixtureConfig(t))
	if rlSvc != nil {
		proxy.rateLimiter = ratelimit.NewClient(rlSvc, time.Second, slog.New(slog.DiscardHandler))
	}

	source.PublishResources(t, resources)
	synctest.Wait()

	return proxy
}
