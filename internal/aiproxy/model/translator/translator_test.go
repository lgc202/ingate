package translator

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/aiproxy/model/sse"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestLookupMatrix(t *testing.T) {
	tests := []struct {
		op     Operation
		schema aidataplane.APISchemaName
		wantOK bool
	}{
		{OpChatCompletions, aidataplane.APISchemaOpenAI, true},
		{OpResponses, aidataplane.APISchemaOpenAI, true},
		{OpMessages, aidataplane.APISchemaOpenAI, true},
		{OpMessages, aidataplane.APISchemaAnthropic, true},
		{OpChatCompletions, aidataplane.APISchemaAnthropic, true},
		{OpResponses, aidataplane.APISchemaAnthropic, false},
	}

	for _, tt := range tests {
		tr, ok := Lookup(tt.op, tt.schema)
		if ok != tt.wantOK || (ok && tr == nil) {
			t.Errorf("Lookup(%v, %q) = (%v, %t), want ok=%t", tt.op, tt.schema, tr, ok, tt.wantOK)
		}
	}
}

func TestParseRequestChatAndResponses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		op    Operation
		body  string
		model string
	}{
		{name: "chat model", op: OpChatCompletions, body: `{"model":"coding","messages":[]}`, model: "coding"},
		{name: "escaped model", op: OpChatCompletions, body: `{"model":"cod\u0069ng"}`, model: "coding"},
		{name: "exact whitespace", op: OpChatCompletions, body: `{"model":" Coding "}`, model: " Coding "},
		{name: "escaped key", op: OpChatCompletions, body: `{"\u006dodel":"coding"}`, model: "coding"},
		{name: "responses background false", op: OpResponses, body: `{"\u006dodel":"coding","background":false}`, model: "coding"},
		{name: "responses background null", op: OpResponses, body: `{"model":"coding","background":null}`, model: "coding"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env, err := ParseRequest(tt.op, []byte(tt.body))
			if err != nil {
				t.Fatalf("ParseRequest(%q) error = %v", tt.body, err)
			}

			if env.Model != tt.model {
				t.Errorf("ParseRequest(%q).Model = %q, want %q", tt.body, env.Model, tt.model)
			}
		})
	}
}

func TestParseRequestRejectsInvalidBodies(t *testing.T) {
	for _, body := range []string{
		"", `null`, `[]`, `"coding"`, `{"model":`, `{"model":"coding"} {}`,
		`{}`, `{"Model":"coding"}`, `{"model":null}`, `{"model":""}`, `{"model":42}`,
		`{"model":true}`, `{"model":{}}`, `{"model":"coding","model":"other"}`,
		`{"model":"coding","\u006dodel":"other"}`, `{"model":"coding","extra":1,"extra":2}`,
		"{\"model\":\"\xff\"}",
	} {
		if env, err := ParseRequest(OpChatCompletions, []byte(body)); env != nil || !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("ParseRequest(Chat, %q) = (%+v, %v), want ErrInvalidRequest", body, env, err)
		}
	}

	for _, body := range []string{
		`{"model":"coding","background":true}`,
		`{"model":"coding","background":"false"}`,
		`{"model":"coding","background":false,"background":true}`,
	} {
		if env, err := ParseRequest(OpResponses, []byte(body)); env != nil || !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("ParseRequest(Responses, %q) = (%+v, %v), want ErrInvalidRequest", body, env, err)
		}
	}
}

func TestOpenAIPassthroughPreservesFieldsAndReusesUnchangedBody(t *testing.T) {
	body := []byte(`{
		"model": "coding",
		"Model": "provider-specific",
		"messages": [{"role":"user","content":"<你好>","model":"nested"}],
		"extra": {"large":9007199254740993,"decimal":1.2300,"empty":null}
	}`)
	original := bytes.Clone(body)
	env, err := ParseRequest(OpChatCompletions, body)
	if err != nil {
		t.Fatalf("ParseRequest() error = %v", err)
	}

	tr, _ := Lookup(OpChatCompletions, aidataplane.APISchemaOpenAI)
	unchanged, err := tr.PrepareRequest(RequestParams{Envelope: env, UpstreamModel: "coding"})
	if err != nil {
		t.Fatalf("PrepareRequest(unchanged) error = %v", err)
	}

	if !bytes.Equal(unchanged.Body, original) || &unchanged.Body[0] != &body[0] {
		t.Error("PrepareRequest(unchanged) did not reuse the original body slice")
	}

	rewritten, err := tr.PrepareRequest(RequestParams{Envelope: env, UpstreamModel: "code-v2", ModelOverride: "code-v2"})
	if err != nil {
		t.Fatalf("PrepareRequest(override) error = %v", err)
	}

	want := decodeJSONMap(t, original)
	want["model"] = "code-v2"
	if diff := cmp.Diff(want, decodeJSONMap(t, rewritten.Body)); diff != "" {
		t.Errorf("PrepareRequest(override) mismatch (-want +got):\n%s", diff)
	}
}

func TestUsageTrackerReadsReportedCountsAndStripsInjectedTail(t *testing.T) {
	for _, tt := range []struct {
		name, mediaType, body string
		op                    Operation
		want                  *TokenUsage
	}{
		{
			name: "chat JSON", mediaType: "application/json; charset=UTF-8", op: OpChatCompletions,
			body: `{"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`,
			want: &TokenUsage{InputTokens: new(uint64(12)), OutputTokens: new(uint64(3))},
		},
		{
			name: "responses JSON with zero", mediaType: "application/json", op: OpResponses,
			body: `{"usage":{"input_tokens":0,"output_tokens":0}}`,
			want: &TokenUsage{InputTokens: new(uint64(0)), OutputTokens: new(uint64(0))},
		},
		{
			name: "chat SSE with BOM and CRLF", mediaType: "text/event-stream", op: OpChatCompletions,
			body: "\uFEFF: keepalive\r\n\r\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3}}\r\n\r\n" +
				"data: [DONE]\r\n\r\n",
			want: &TokenUsage{InputTokens: new(uint64(12)), OutputTokens: new(uint64(3))},
		},
		{
			name: "responses SSE multiline CR flush at EOF", mediaType: "text/event-stream", op: OpResponses,
			body: "event: response.completed\r" +
				"data: {\"type\":\"response.completed\",\r" +
				"data: \"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
		{
			name: "anthropic SSE merges start and delta cache tokens", mediaType: "text/event-stream", op: OpMessages,
			body: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":20,\"cache_creation_input_tokens\":10,\"cache_read_input_tokens\":5,\"output_tokens\":1}}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":17}}\n\n",
			want: &TokenUsage{InputTokens: new(uint64(35)), OutputTokens: new(uint64(17))},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := testResponse(tt.mediaType, iotest.OneByteReader(strings.NewReader(tt.body)))
			tracker := newUsageTracker(upstream, tt.op, false)
			if tracker == nil {
				t.Fatalf("newUsageTracker(%q) = nil", tt.mediaType)
			}

			gotBody, err := io.ReadAll(tracker)
			if err != nil || string(gotBody) != tt.body {
				t.Errorf("ReadAll() = %q, %v, want original body", gotBody, err)
			}

			if diff := cmp.Diff(tt.want, tracker.result()); diff != "" {
				t.Errorf("Usage mismatch (-want +got):\n%s", diff)
			}
		})
	}

	// 验证网关注入 include_usage 后，剥离纯用量尾块且保留用量计数。
	raw := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\r\n\r\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3}}\r\n\r\n" +
		"data: [DONE]\r\n\r\n"
	wantOut := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\r\n\r\n" +
		"data: [DONE]\r\n\r\n"
	tracker := newUsageTracker(testResponse("text/event-stream", iotest.OneByteReader(strings.NewReader(raw))), OpChatCompletions, true)
	got, err := io.ReadAll(tracker)
	if err != nil || string(got) != wantOut {
		t.Errorf("ReadAll(stripped SSE) = %q, %v, want %q", string(got), err, wantOut)
	}

	if diff := cmp.Diff(&TokenUsage{InputTokens: new(uint64(7)), OutputTokens: new(uint64(3))}, tracker.result()); diff != "" {
		t.Errorf("stripped SSE usage mismatch (-want +got):\n%s", diff)
	}
}

func TestUsageTrackerSkipsOversizedAndPreservesReadError(t *testing.T) {
	const reported = `{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2}}`
	oversized := strings.Repeat(" ", sse.MaxEventBytes) + reported
	body := "data: " + oversized + "\n\ndata: " + reported + "\n\n"
	tracker := newUsageTracker(testResponse("text/event-stream", strings.NewReader(body)), OpChatCompletions, false)
	n, err := io.Copy(io.Discard, tracker)
	if err != nil || n != int64(len(body)) {
		t.Fatalf("Copy(oversized SSE) = %d, %v, want %d bytes", n, err, len(body))
	}

	want := &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))}
	if diff := cmp.Diff(want, tracker.result()); diff != "" {
		t.Errorf("resumed SSE usage mismatch (-want +got):\n%s", diff)
	}

	cause := errors.New("upstream interrupted")
	errTracker := newUsageTracker(
		testResponse("application/json", io.MultiReader(strings.NewReader(reported), iotest.ErrReader(cause))),
		OpChatCompletions,
		false,
	)
	if _, err := io.ReadAll(errTracker); !errors.Is(err, cause) || errTracker.result() != nil {
		t.Errorf("interrupted JSON = (%v, %+v), want cause and nil usage", err, errTracker.result())
	}
}

func testResponse(mediaType string, body io.Reader) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {mediaType}},
		Body:          io.NopCloser(body),
		ContentLength: -1,
	}
}

func TestPassthroughDoesNotMutateEnvelopeAcrossRetries(t *testing.T) {
	t.Run("openai", func(t *testing.T) {
		raw := []byte(`{"model":"coding","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		env, err := ParseRequest(OpChatCompletions, raw)
		if err != nil {
			t.Fatalf("ParseRequest() error = %v", err)
		}

		tr, ok := Lookup(OpChatCompletions, aidataplane.APISchemaOpenAI)
		if !ok {
			t.Fatal("Lookup(chat, OpenAI) not found")
		}

		// 1. 首次尝试改写 model 并注入 stream_options.include_usage。
		first, err := tr.PrepareRequest(RequestParams{
			Envelope:          env,
			UpstreamModel:     "primary-model",
			ModelOverride:     "primary-model",
			EnsureStreamUsage: true,
		})
		if err != nil {
			t.Fatalf("first PrepareRequest() error = %v", err)
		}

		firstFields := decodeJSONMap(t, first.Body)
		if firstFields["model"] != "primary-model" {
			t.Fatalf("first model = %v, want primary-model", firstFields["model"])
		}

		// 2. 降级到无 modelOverride 的备上游：必须保持原请求 model 且仍正确注入 include_usage。
		second, err := tr.PrepareRequest(RequestParams{
			Envelope:          env,
			UpstreamModel:     "coding",
			EnsureStreamUsage: true,
		})
		if err != nil {
			t.Fatalf("second PrepareRequest() error = %v", err)
		}

		secondFields := decodeJSONMap(t, second.Body)
		if secondFields["model"] != "coding" {
			t.Errorf("second model = %v, want original model coding", secondFields["model"])
		}

		streamOpts, _ := secondFields["stream_options"].(map[string]any)
		if streamOpts["include_usage"] != true {
			t.Errorf("second stream_options = %v, want include_usage=true", secondFields["stream_options"])
		}

		state, _ := second.State.(openAIPassthroughState)
		if !state.injectedStreamUsage {
			t.Error("second state.injectedStreamUsage = false, want true")
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		raw := []byte(`{"model":"claude-alias","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
		env, err := ParseRequest(OpMessages, raw)
		if err != nil {
			t.Fatalf("ParseRequest() error = %v", err)
		}

		tr, ok := Lookup(OpMessages, aidataplane.APISchemaAnthropic)
		if !ok {
			t.Fatal("Lookup(messages, Anthropic) not found")
		}

		if _, err := tr.PrepareRequest(RequestParams{
			Envelope:      env,
			UpstreamModel: "claude-primary",
			ModelOverride: "claude-primary",
		}); err != nil {
			t.Fatalf("first PrepareRequest() error = %v", err)
		}

		if got := string(env.Fields["model"]); got != `"claude-alias"` {
			t.Errorf("env.Fields[model] mutated to %s, want %q", got, `"claude-alias"`)
		}
	})
}

func decodeJSONMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatalf("Decode(JSON) error = %v", err)
	}

	return fields
}
