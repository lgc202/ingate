// Package openai 定义 AI Proxy 使用的 OpenAI 响应结构与用量读取逻辑。
package openai

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
)

// maxUsageCaptureBytes 限制用于提取用量的单个 JSON 正文或 SSE 事件大小。
const maxUsageCaptureBytes = 1 << 20

// UsageOperation selects the usage fields for a model operation.
type UsageOperation uint8

const (
	// ChatCompletionUsage reads Chat Completions token counts.
	ChatCompletionUsage UsageOperation = iota
	// ResponsesUsage reads Responses token counts.
	ResponsesUsage
)

// TokenUsage 保存上游明确报告的用量。nil 字段表示该项未上报。
type TokenUsage struct {
	InputTokens  *uint64
	OutputTokens *uint64
}

// UsageReader 在读取上游响应时提取用量，保留 Body 的字节、读取错误和关闭语义。
type UsageReader struct {
	io.ReadCloser

	decode func([]byte) *TokenUsage
	stream *usageEventStream
	usage  *TokenUsage
	body   []byte
	done   bool
}

type responseTokenCounts struct {
	InputTokens  *uint64 `json:"input_tokens"`
	OutputTokens *uint64 `json:"output_tokens"`
}

// NewUsageReader 包装成功响应的 Body。operation 决定读取 Chat Completions 还是 Responses 字段。
// 返回 nil 时，调用方直接读取并关闭原始 Body。
func NewUsageReader(response *http.Response, operation UsageOperation) *UsageReader {
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil
	}

	if encoding := strings.TrimSpace(response.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return nil
	}

	reader := &UsageReader{ReadCloser: response.Body}
	switch mediaType {
	case "application/json":
		if response.ContentLength > maxUsageCaptureBytes {
			return nil
		}

		reader.decode = responseUsage
	case "text/event-stream":
		reader.decode = responseEventUsage
		reader.stream = &usageEventStream{}
	default:
		return nil
	}

	if operation == ChatCompletionUsage {
		reader.decode = chatCompletionUsage
	}

	return reader
}

// Read 只观察本次读取的字节，不为提取用量提前读取后续数据。
func (r *UsageReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if r.stream != nil {
		r.stream.observe(p[:n], r.decode)
		if err == io.EOF {
			r.stream.finishEvent(r.decode)
		}
	} else {
		r.observeJSON(p[:n], err == io.EOF)
	}

	return n, err
}

// Usage 返回观察到的用量。未读到完整用量时返回 nil，实际为零的用量仍返回计数。
func (r *UsageReader) Usage() *TokenUsage {
	if r.stream != nil {
		return r.stream.usage
	}

	return r.usage
}

func (r *UsageReader) observeJSON(chunk []byte, complete bool) {
	if r.done {
		return
	}

	if len(chunk) > maxUsageCaptureBytes-len(r.body) {
		r.body = nil
		r.done = true

		return
	}

	r.body = append(r.body, chunk...)
	if complete {
		r.usage = r.decode(r.body)
		r.body = nil
		r.done = true
	}
}

func chatCompletionUsage(body []byte) *TokenUsage {
	var completion struct {
		Usage struct {
			PromptTokens     *uint64 `json:"prompt_tokens"`
			CompletionTokens *uint64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &completion); err != nil {
		return nil
	}

	return tokenUsage(completion.Usage.PromptTokens, completion.Usage.CompletionTokens)
}

func responseUsage(body []byte) *TokenUsage {
	var response struct {
		Usage responseTokenCounts `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil
	}

	return tokenUsage(response.Usage.InputTokens, response.Usage.OutputTokens)
}

func responseEventUsage(body []byte) *TokenUsage {
	var event struct {
		Type     string `json:"type"`
		Response struct {
			Usage responseTokenCounts `json:"usage"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return nil
	}

	switch event.Type {
	case "response.completed", "response.incomplete", "response.failed":
		return tokenUsage(event.Response.Usage.InputTokens, event.Response.Usage.OutputTokens)
	default:
		return nil
	}
}

func tokenUsage(inputTokens, outputTokens *uint64) *TokenUsage {
	if inputTokens == nil && outputTokens == nil {
		return nil
	}

	return &TokenUsage{InputTokens: inputTokens, OutputTokens: outputTokens}
}
