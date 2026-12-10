package openai

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/go-cmp/cmp"
)

func TestUsageReaderReadsReportedCounts(t *testing.T) {
	for _, tt := range []struct {
		name, mediaType, body string
		operation             UsageOperation
		want                  *TokenUsage
	}{
		{
			name: "chat JSON", mediaType: "application/json; charset=UTF-8", operation: ChatCompletionUsage,
			body: `{"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`,
			want: &TokenUsage{InputTokens: new(uint64(12)), OutputTokens: new(uint64(3))},
		},
		{
			name: "responses JSON with zero", mediaType: "application/json", operation: ResponsesUsage,
			body: `{"usage":{"input_tokens":0,"output_tokens":0}}`, want: &TokenUsage{InputTokens: new(uint64(0)), OutputTokens: new(uint64(0))},
		},
		{
			name: "partial counts", mediaType: "application/json", operation: ResponsesUsage,
			body: `{"usage":{"input_tokens":12}}`, want: &TokenUsage{InputTokens: new(uint64(12))},
		},
		{
			name: "invalid counts", mediaType: "application/json", operation: ChatCompletionUsage,
			body: `{"usage":{"prompt_tokens":12,"completion_tokens":-1}}`,
		},
		{
			name: "trailing JSON", mediaType: "application/json", operation: ResponsesUsage,
			body: `{"usage":{"input_tokens":12,"output_tokens":3}} {}`,
		},
		{
			name: "chat SSE usage block", mediaType: "text/event-stream", operation: ChatCompletionUsage,
			body: ": keepalive\r\n\r\n" +
				"data: {\"choices\":[{\"delta\":{}}],\"usage\":null}\r\n\r\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3}}\r\n\r\n" +
				"data: [DONE]\r\n\r\n",
			want: &TokenUsage{InputTokens: new(uint64(12)), OutputTokens: new(uint64(3))},
		},
		{
			name: "chat SSE usage alongside choices", mediaType: "text/event-stream", operation: ChatCompletionUsage,
			body: "data: {\"choices\":[{\"delta\":{}}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3}}\n\n",
			want: &TokenUsage{InputTokens: new(uint64(12)), OutputTokens: new(uint64(3))},
		},
		{
			name: "chat SSE latest usage without choices", mediaType: "text/event-stream", operation: ChatCompletionUsage,
			body: "data: {\"usage\":{\"prompt_tokens\":3}}\n\n" +
				"data: {\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n\n" +
				"data: {\"choices\":[{\"delta\":{}}]}\n\n" +
				"data: {\"usage\":null}\n\n",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
		{
			name: "BOM is ignored only at stream start", mediaType: "text/event-stream", operation: ChatCompletionUsage,
			body: "\uFEFFdata: {\"usage\":{\"prompt_tokens\":5}}\n\n" +
				"\uFEFFdata: {\"usage\":{\"prompt_tokens\":99}}\n\n",
			want: &TokenUsage{InputTokens: new(uint64(5))},
		},
		{
			name: "responses SSE multiline", mediaType: "text/event-stream", operation: ResponsesUsage,
			body: "\uFEFFevent: response.completed\r" +
				"data: {\"type\":\"response.completed\",\r" +
				"data: \"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}\r\r",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
		{
			name: "responses SSE incomplete result with usage", mediaType: "text/event-stream", operation: ResponsesUsage,
			body: "data: {\"type\":\"response.incomplete\",\"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}\n\n",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
		{
			name: "responses SSE nonterminal event", mediaType: "text/event-stream", operation: ResponsesUsage,
			body: "data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}\n\n",
		},
		{
			name: "responses SSE flush at EOF", mediaType: "text/event-stream", operation: ResponsesUsage,
			body: "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":2}}}",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := usageResponse(tt.mediaType, iotest.OneByteReader(strings.NewReader(tt.body)))
			reader := NewUsageReader(upstream, tt.operation)
			if reader == nil {
				t.Fatalf("NewUsageReader(%q) = nil, want reader", tt.mediaType)
			}

			body, err := io.ReadAll(reader)
			if err != nil || string(body) != tt.body {
				t.Errorf("ReadAll(usage reader for %q) = %q, %v, want original body", tt.mediaType, body, err)
			}

			if diff := cmp.Diff(tt.want, reader.Usage()); diff != "" {
				t.Errorf("Usage(%q) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestUsageReaderSkipsOversizedCapture(t *testing.T) {
	const reported = `{"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2}}`
	oversized := strings.Repeat(" ", maxUsageCaptureBytes) + reported
	for _, tt := range []struct {
		name, mediaType, body string
		want                  *TokenUsage
	}{
		{
			name: "JSON", mediaType: "application/json",
			body: oversized,
		},
		{
			name: "SSE", mediaType: "text/event-stream",
			body: "data: " + oversized + "\n\n",
		},
		{
			name: "SSE resumes after blank line", mediaType: "text/event-stream",
			body: "data: " + oversized + "\n\ndata: " + reported + "\n\n",
			want: &TokenUsage{InputTokens: new(uint64(5)), OutputTokens: new(uint64(2))},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := usageResponse(tt.mediaType, strings.NewReader(tt.body))
			reader := NewUsageReader(upstream, ChatCompletionUsage)
			n, err := io.Copy(io.Discard, reader)
			if err != nil || n != int64(len(tt.body)) {
				t.Errorf("Copy(oversized %s) = %d, %v, want %d bytes and no error", tt.name, n, err, len(tt.body))
			}

			if diff := cmp.Diff(tt.want, reader.Usage()); diff != "" {
				t.Errorf("Usage(oversized %s) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestUsageReaderPreservesReadError(t *testing.T) {
	const body = `{"usage":{"input_tokens":12,"output_tokens":3}}`
	cause := errors.New("upstream interrupted")
	upstream := usageResponse("application/json", io.MultiReader(strings.NewReader(body), iotest.ErrReader(cause)))
	reader := NewUsageReader(upstream, ResponsesUsage)

	got, err := io.ReadAll(reader)

	if !errors.Is(err, cause) || string(got) != body || reader.Usage() != nil {
		t.Errorf("ReadAll(interrupted JSON) = %q, %v, usage %v, want original body, original error, and unknown usage", got, err, reader.Usage())
	}
}

func usageResponse(mediaType string, body io.Reader) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {mediaType}},
		Body:          io.NopCloser(body),
		ContentLength: -1,
	}
}
