package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseChatCompletions(t *testing.T) {
	for _, tt := range []struct {
		name  string
		body  string
		model string
	}{
		{name: "model", body: `{"model":"coding","messages":[]}`, model: "coding"},
		{name: "escaped model", body: `{"model":"cod\u0069ng"}`, model: "coding"},
		{name: "exact whitespace", body: `{"model":" Coding "}`, model: " Coding "},
		{name: "escaped key", body: `{"\u006dodel":"coding"}`, model: "coding"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := parseRequest([]byte(tt.body))
			if err != nil {
				t.Fatalf("parseRequest(%q) error = %v", tt.body, err)
			}

			if got := req.model; got != tt.model {
				t.Errorf("parseRequest(%q).model = %q, want %q", tt.body, got, tt.model)
			}
		})
	}
}

func TestParseChatCompletionsRejectsInvalidBody(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
	}{
		{name: "empty"},
		{name: "invalid JSON", body: `{"model":"coding"`},
		{name: "null", body: `null`},
		{name: "array", body: `[{"model":"coding"}]`},
		{name: "string", body: `"coding"`},
		{name: "missing model", body: `{"messages":[]}`},
		{name: "wrong case", body: `{"Model":"coding"}`},
		{name: "null model", body: `{"model":null}`},
		{name: "empty model", body: `{"model":""}`},
		{name: "number model", body: `{"model":42}`},
		{name: "boolean model", body: `{"model":true}`},
		{name: "object model", body: `{"model":{}}`},
		{name: "multiple documents", body: `{"model":"coding"} {}`},
		{name: "duplicate model", body: `{"model":"coding","model":"other"}`},
		{name: "duplicate escaped model", body: `{"model":"coding","\u006dodel":"other"}`},
		{name: "duplicate extension", body: `{"model":"coding","extra":1,"extra":2}`},
		{name: "invalid UTF-8", body: "{\"model\":\"\xff\"}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := parseRequest([]byte(tt.body))

			if err == nil || req != nil {
				t.Errorf("parseRequest(%q) = (%+v, %v), want nil request and error", tt.body, req, err)
			}
		})
	}
}

func TestParseChatCompletionsPreservesErrorCause(t *testing.T) {
	_, err := parseRequest([]byte(`{"model":42}`))

	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Errorf("parseRequest(number model) error = %v, want wrapped *json.UnmarshalTypeError", err)
	}
}

func TestParseChatCompletionsOwnsFields(t *testing.T) {
	body := []byte(`{"model":"cod\u0069ng","messages":[]}`)
	req, err := parseRequest(body)
	if err != nil {
		t.Fatalf("parseRequest(valid body) error = %v", err)
	}

	for i := range body {
		body[i] = 'x'
	}

	if req.model != "coding" {
		t.Errorf("parseRequest() model after source mutation = %q, want coding", req.model)
	}
}

func TestParseResponses(t *testing.T) {
	for _, body := range []string{
		`{"model":"coding","input":"hello"}`,
		`{"model":"coding","input":[{"role":"user","content":"hello"}],"stream":true}`,
		`{"model":"cod\u0069ng","previous_response_id":"resp_1"}`,
		`{"\u006dodel":"coding","background":false}`,
		`{"model":"coding","background":null,"conversation":"conv_1"}`,
	} {
		req, err := parseResponses([]byte(body))
		if err != nil {
			t.Fatalf("parseResponses(%q) error = %v, want nil", body, err)
		}

		if req.model != "coding" {
			t.Errorf("parseResponses(%q) = %+v, want coding and non-background request", body, req)
		}
	}
}

func TestParseResponsesRejectsInvalidRequests(t *testing.T) {
	for _, body := range []string{
		"", `null`, `[]`, `"coding"`, `{"model":`, `{"model":"coding"} {}`,
		`{}`, `{"Model":"coding"}`, `{"model":null}`, `{"model":""}`, `{"model":23}`,
		`{"model":true}`, `{"model":{}}`, `{"model":["coding"]}`,
		`{"model":"coding","model":"other"}`, `{"model":"coding","\u006dodel":"other"}`,
		`{"model":"coding","background":false,"background":true}`,
		`{"model":"coding","background":true}`, `{"model":"coding","background":"false"}`,
		`{"model":"coding","background":1}`, `{"model":"coding","extra":1,"extra":2}`,
		"{\"model\":\"\xff\"}",
	} {
		req, err := parseResponses([]byte(body))

		if req != nil || err == nil {
			t.Errorf("parseResponses(%q) = (%+v, %v), want nil and error", body, req, err)
		}
	}
}

func TestParseResponsesPreservesErrorCause(t *testing.T) {
	_, err := parseResponses([]byte(`{"model":"coding","background":"true"}`))

	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Errorf("parseResponses(string background) error = %v, want wrapped JSON type error", err)
	}
}

func TestParseResponsesOwnsModel(t *testing.T) {
	body := []byte(`{"model":"cod\u0069ng","input":"hello"}`)
	req, err := parseResponses(body)
	if err != nil {
		t.Fatalf("parseResponses(valid body) error = %v", err)
	}

	for i := range body {
		body[i] = 'x'
	}

	if req.model != "coding" {
		t.Errorf("parseResponses() model after source mutation = %q, want coding", req.model)
	}
}

func TestRewriteModelPreservesFields(t *testing.T) {
	body := []byte(`{
		"model": "coding",
		"Model": "provider-specific",
		"messages": [{"role":"user","content":"<你好>","model":"nested"}],
		"stream": true,
		"stream_options": {"include_usage":false,"continuous_usage_stats":true},
		"extra": {"large":9007199254740993,"exponent":1e400,"decimal":1.2300,"empty":null}
	}`)
	req, err := parseRequest(body)
	if err != nil {
		t.Fatalf("parseRequest(provider extensions) error = %v", err)
	}

	want := decodeRequest(t, body)
	want["model"] = "code-v2"

	encoded, _, err := prepareOutboundBody(body, req, "code-v2", chatCompletionUsageOp, false)
	if err != nil {
		t.Fatalf("rewriteModel(code-v2) error = %v", err)
	}

	if diff := cmp.Diff(want, decodeRequest(t, encoded)); diff != "" {
		t.Errorf("rewriteModel(code-v2) changed unrelated JSON values (-want +got):\n%s", diff)
	}

	if got := req.model; got != "coding" {
		t.Errorf("parseRequest(original body).model after translation = %q, want coding", got)
	}

	want["model"] = "other\"\\模型"

	other, _, err := prepareOutboundBody(body, req, "other\"\\模型", chatCompletionUsageOp, false)
	if err != nil {
		t.Fatalf("rewriteModel(escaped model) error = %v", err)
	}

	if diff := cmp.Diff(want, decodeRequest(t, other)); diff != "" {
		t.Errorf("rewriteModel(escaped model) mismatch (-want +got):\n%s", diff)
	}
}

func TestRewriteModelReusesBodyOnlyIfUnchanged(t *testing.T) {
	body := []byte(" { \"model\" : \"coding\", \"messages\" : [] }\n")
	original := bytes.Clone(body)
	req, err := parseRequest(body)
	if err != nil {
		t.Fatalf("parseRequest(valid body) error = %v", err)
	}

	for _, override := range []string{"", "coding", "code-v2", "other"} {
		want := decodeRequest(t, original)
		if override != "" {
			want["model"] = override
		}

		encoded, _, err := prepareOutboundBody(body, req, override, chatCompletionUsageOp, false)
		if err != nil {
			t.Fatalf("rewriteModel(%q) error = %v", override, err)
		}

		if diff := cmp.Diff(want, decodeRequest(t, encoded)); diff != "" {
			t.Errorf("rewriteModel(%q) mismatch (-want +got):\n%s", override, diff)
		}

		if override == "" || override == "coding" {
			if !bytes.Equal(encoded, original) || &encoded[0] != &body[0] {
				t.Errorf("rewriteModel(%q) did not reuse the original body", override)
			}

			continue
		}

		if !bytes.Equal(body, original) {
			t.Errorf("rewriteModel(%q) mutated source = %q, want %q", override, body, original)
		}

		for i := range encoded {
			encoded[i] = 'x'
		}

		if !bytes.Equal(body, original) {
			t.Errorf("rewriteModel(%q) result aliases source = %q, want %q", override, body, original)
		}
	}

	want := decodeRequest(t, original)
	want["model"] = "code-v2"
	encoded, _, err := prepareOutboundBody(body, req, "code-v2", chatCompletionUsageOp, false)
	if err != nil {
		t.Fatalf("rewriteModel(code-v2) error = %v", err)
	}

	for i := range body {
		body[i] = 'x'
	}

	if diff := cmp.Diff(want, decodeRequest(t, encoded)); diff != "" {
		t.Errorf("rewriteModel() retained mutable source (-want +got):\n%s", diff)
	}
}

func TestRewriteModelPreservesResponsesFields(t *testing.T) {
	body := []byte(`{"model":"coding","input":[{"role":"user","content":"hello"}],"background":false,"previous_response_id":"resp_1","tools":[{"type":"function","name":"lookup"}],"vendor":{"large":9007199254740993}}`)
	req, err := parseResponses(body)
	if err != nil {
		t.Fatalf("parseResponses(provider extensions) error = %v", err)
	}

	want := decodeRequest(t, body)
	want["model"] = "code-v2"

	encoded, _, err := prepareOutboundBody(body, req, "code-v2", responsesUsageOp, false)
	if err != nil {
		t.Fatalf("rewriteModel(Responses) error = %v", err)
	}

	if diff := cmp.Diff(want, decodeRequest(t, encoded)); diff != "" {
		t.Errorf("rewriteModel(Responses) changed unrelated fields (-want +got):\n%s", diff)
	}
}

func decodeRequest(t *testing.T, body []byte) map[string]any {
	t.Helper()
	if !json.Valid(body) {
		t.Fatalf("rewriteModel() body = %q, want a single valid JSON document", body)
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatalf("Decode(request body) error = %v", err)
	}

	return fields
}
