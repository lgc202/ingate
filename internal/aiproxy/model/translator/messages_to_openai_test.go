package translator

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestMessagesToOpenAIRequestAndJSONResponse(t *testing.T) {
	tr, ok := Lookup(OpMessages, aidataplane.APISchemaOpenAI)
	if !ok {
		t.Fatal("Lookup(OpMessages, OpenAI) = false, want true")
	}

	raw := `{
		"model": "claude-sonnet-4-6",
		"max_tokens": 512,
		"system": [{"type":"text","text":"Be helpful."},{"type":"text","text":"Reply in Go."}],
		"messages": [
			{"role":"user","content":[{"type":"text","text":"Look:"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]},
			{"role":"assistant","content":[{"type":"text","text":"Calling tool"},{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Tokyo"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"22C"},{"type":"text","text":"Thanks"}]}
		],
		"stop_sequences": ["END"],
		"tools": [{"name":"get_weather","description":"Fetch weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}],
		"tool_choice": {"type":"tool","name":"get_weather"}
	}`
	env, err := ParseRequest(OpMessages, []byte(raw))
	if err != nil {
		t.Fatalf("ParseRequest() error = %v", err)
	}

	spec, err := tr.PrepareRequest(RequestParams{
		Envelope:      env,
		UpstreamModel: "deepseek-chat",
	})
	if err != nil {
		t.Fatalf("PrepareRequest() error = %v", err)
	}

	if spec.Path != "chat/completions" {
		t.Errorf("spec.Path = %q, want chat/completions", spec.Path)
	}

	var gotReq openai.ChatRequest
	if err := json.Unmarshal(spec.Body, &gotReq); err != nil {
		t.Fatalf("Unmarshal(translated chat request) error = %v", err)
	}

	if gotReq.Model != "deepseek-chat" || gotReq.MaxTokens == nil || *gotReq.MaxTokens != 512 {
		t.Errorf("model/max_tokens = (%q, %v), want deepseek-chat / 512", gotReq.Model, gotReq.MaxTokens)
	}

	// system + user(image) + assistant(tool_calls) + tool + user("Thanks") = 5 条消息。
	if len(gotReq.Messages) != 5 || gotReq.Messages[0].Role != "system" ||
		gotReq.Messages[2].Role != "assistant" || len(gotReq.Messages[2].ToolCalls) != 1 ||
		gotReq.Messages[3].Role != "tool" || gotReq.Messages[3].ToolCallID != "toolu_1" ||
		gotReq.Messages[4].Role != "user" {
		t.Fatalf("translated messages = %+v, want 5 structured messages", gotReq.Messages)
	}

	if len(gotReq.Tools) != 1 || gotReq.Tools[0].Function.Name != "get_weather" {
		t.Errorf("translated tools = %+v, want get_weather function tool", gotReq.Tools)
	}

	if !strings.Contains(string(gotReq.ToolChoice), `"get_weather"`) {
		t.Errorf("translated tool_choice = %s, want named function get_weather", gotReq.ToolChoice)
	}

	// 验证非流式 OpenAI 响应（含思维链与工具调用）翻译回 Anthropic MessageResponse。
	resp := testResponse("application/json", strings.NewReader(`{
		"id": "chatcmpl-1",
		"object": "chat.completion",
		"model": "deepseek-chat",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"reasoning_content": "thinking...",
				"content": "Checking Tokyo.",
				"tool_calls": [{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Tokyo\"}"}}]
			},
			"finish_reason": "tool_calls"
		}],
		"usage": {"prompt_tokens": 42, "completion_tokens": 18, "total_tokens": 60}
	}`))
	usageFn, err := tr.WrapResponse(resp, ResponseParams{RequestedModel: "claude-sonnet-4-6", TrackUsage: true})
	if err != nil {
		t.Fatalf("WrapResponse(JSON) error = %v", err)
	}

	var gotResp anthropic.MessageResponse
	if err := json.NewDecoder(resp.Body).Decode(&gotResp); err != nil {
		t.Fatalf("Decode(Anthropic MessageResponse) error = %v", err)
	}

	if gotResp.Type != "message" || gotResp.Role != "assistant" || gotResp.StopReason == nil || *gotResp.StopReason != "tool_use" {
		t.Fatalf("translated response header = %+v, want type=message stop_reason=tool_use", gotResp)
	}

	if len(gotResp.Content) != 3 || gotResp.Content[0].Thinking == nil || gotResp.Content[0].Thinking.Thinking != "thinking..." ||
		gotResp.Content[1].Text == nil || gotResp.Content[1].Text.Text != "Checking Tokyo." ||
		gotResp.Content[2].ToolUse == nil || gotResp.Content[2].ToolUse.Name != "get_weather" {
		t.Errorf("translated content blocks = %+v", gotResp.Content)
	}

	wantUsage := &TokenUsage{InputTokens: new(uint64(42)), OutputTokens: new(uint64(18))}
	if diff := cmp.Diff(wantUsage, usageFn()); diff != "" {
		t.Errorf("usage mismatch (-want +got):\n%s", diff)
	}
}

func TestMessagesToOpenAISSEAndErrorTranslation(t *testing.T) {
	tr, _ := Lookup(OpMessages, aidataplane.APISchemaOpenAI)

	env, err := ParseRequest(OpMessages, []byte(`{"model":"claude","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("ParseRequest(SSE) error = %v", err)
	}

	spec, err := tr.PrepareRequest(RequestParams{Envelope: env, UpstreamModel: "qwen-max"})
	if err != nil {
		t.Fatalf("PrepareRequest(SSE) error = %v", err)
	}

	if !strings.Contains(string(spec.Body), `"include_usage":true`) {
		t.Errorf("SSE outbound request = %s, want stream_options.include_usage=true", spec.Body)
	}

	openAISSE := strings.Join([]string{
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"step1"}}]}`,
		"",
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[{"index":0,"delta":{"content":"Hello"}}]}`,
		"",
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"lookup","arguments":""}}]}}]}`,
		"",
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"k\":1}"}}]}}]}`,
		"",
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		"",
		`data: {"id":"chatcmpl-sse","model":"qwen-max","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":14,"total_tokens":44}}`,
		"",
		`data: [DONE]`,
		"",
		"",
	}, "\n")

	resp := testResponse("text/event-stream", strings.NewReader(openAISSE))
	usageFn, err := tr.WrapResponse(resp, ResponseParams{RequestedModel: "claude", TrackUsage: true})
	if err != nil {
		t.Fatalf("WrapResponse(SSE) error = %v", err)
	}

	rawOut, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll(translated Anthropic SSE) error = %v", err)
	}

	out := string(rawOut)
	for _, want := range []string{
		"event: message_start\n",
		`"type":"thinking"`,
		`"type":"thinking_delta","thinking":"step1"`,
		`"type":"text_delta","text":"Hello"`,
		`"type":"tool_use","id":"call_9","name":"lookup"`,
		`"type":"input_json_delta","partial_json":"{\"k\":1}"`,
		"event: content_block_stop\n",
		"event: message_delta\n",
		`"stop_reason":"tool_use"`,
		`"output_tokens":14`,
		"event: message_stop\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("translated Anthropic SSE missing %q in:\n%s", want, out)
		}
	}

	wantUsage := &TokenUsage{InputTokens: new(uint64(30)), OutputTokens: new(uint64(14))}
	if diff := cmp.Diff(wantUsage, usageFn()); diff != "" {
		t.Errorf("translated SSE usage mismatch (-want +got):\n%s", diff)
	}

	// 验证上游 OpenAI 错误体转换为 Anthropic 错误体。
	errResp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"rate limited upstream","type":"rate_limit_error"}}`)),
	}
	if _, err := tr.WrapResponse(errResp, ResponseParams{RequestedModel: "claude"}); err != nil {
		t.Fatalf("WrapResponse(error) error = %v", err)
	}

	var gotErr anthropic.ErrorResponse
	if err := json.NewDecoder(errResp.Body).Decode(&gotErr); err != nil {
		t.Fatalf("Decode(Anthropic error) error = %v", err)
	}

	if gotErr.Type != "error" || gotErr.Error.Type != "rate_limit_error" || gotErr.Error.Message != "rate limited upstream" {
		t.Errorf("translated upstream error = %+v, want rate_limit_error / rate limited upstream", gotErr)
	}
}
