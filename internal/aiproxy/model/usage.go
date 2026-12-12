package model

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// maxUsageCaptureBytes 限制用于提取用量的单个 JSON 正文或 SSE 事件大小。
const maxUsageCaptureBytes = 1 << 20

type usageOperation uint8

const (
	chatCompletionUsageOp usageOperation = iota
	responsesUsageOp
)

type tokenUsage struct {
	inputTokens  *uint64
	outputTokens *uint64
}

type usageTracker struct {
	io.ReadCloser

	decode func([]byte) *tokenUsage
	stream *usageEventStream
	usage  *tokenUsage
	body   []byte
	done   bool
}

type responseTokenCounts struct {
	InputTokens  *uint64 `json:"input_tokens"`
	OutputTokens *uint64 `json:"output_tokens"`
}

// usageEventStream 保留一个待分派的 SSE 事件。超过限制的事件丢弃到下一个空行。
type usageEventStream struct {
	event       []byte
	started     bool
	hasLineData bool
	skipLF      bool
	beyondLimit bool
	usage       *tokenUsage
}

// newUsageTracker 包装成功响应的 Body；返回 nil 时调用方直接读取原始 Body。
func newUsageTracker(response *http.Response, operation usageOperation) *usageTracker {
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

	reader := &usageTracker{ReadCloser: response.Body}
	switch mediaType {
	case "application/json":
		if response.ContentLength > maxUsageCaptureBytes {
			return nil
		}

		reader.decode = responseUsage
		if operation == chatCompletionUsageOp {
			reader.decode = chatCompletionUsage
		}
	case "text/event-stream":
		reader.decode = responseEventUsage
		if operation == chatCompletionUsageOp {
			reader.decode = chatCompletionUsage
		}

		reader.stream = &usageEventStream{}
	default:
		return nil
	}

	return reader
}

func (op usageOperation) publicPath() string {
	if op == responsesUsageOp {
		return aidataplane.ModelResponsesPath
	}

	return aidataplane.ModelChatCompletionsPath
}

func (op usageOperation) upstreamPath() string {
	if op == responsesUsageOp {
		return "responses"
	}

	return "chat/completions"
}

func (r *usageTracker) Read(p []byte) (int, error) {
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

func (r *usageTracker) result() *tokenUsage {
	if r.stream != nil {
		return r.stream.usage
	}

	return r.usage
}

func (r *usageTracker) observeJSON(chunk []byte, complete bool) {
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

func (s *usageEventStream) observe(chunk []byte, decode func([]byte) *tokenUsage) {
	for len(chunk) > 0 {
		if s.skipLF {
			s.skipLF = false
			if chunk[0] == '\n' {
				chunk = chunk[1:]
				continue
			}
		}

		end := bytes.IndexAny(chunk, "\r\n")
		if end < 0 {
			s.appendEvent(chunk)
			s.hasLineData = true

			return
		}

		if end == 0 && !s.hasLineData {
			s.finishEvent(decode)
		} else {
			s.appendEvent(chunk[:end])
			s.appendEvent([]byte{'\n'})
		}

		s.hasLineData = false
		s.skipLF = chunk[end] == '\r'
		chunk = chunk[end+1:]
	}
}

func (s *usageEventStream) appendEvent(chunk []byte) {
	if s.beyondLimit {
		return
	}

	if len(chunk) > maxUsageCaptureBytes-len(s.event) {
		s.event = nil
		s.beyondLimit = true

		return
	}

	s.event = append(s.event, chunk...)
}

func (s *usageEventStream) finishEvent(decode func([]byte) *tokenUsage) {
	if !s.beyondLimit && bytes.Contains(s.event, []byte(`"usage"`)) {
		event := s.event
		if !s.started {
			event = bytes.TrimPrefix(event, []byte("\uFEFF"))
		}

		if data := eventData(event); len(data) != 0 {
			if usage := decode(data); usage != nil {
				s.usage = usage
			}
		}
	}

	s.started = true
	s.event = s.event[:0]
	s.beyondLimit = false
}

func chatCompletionUsage(body []byte) *tokenUsage {
	var completion struct {
		Usage struct {
			PromptTokens     *uint64 `json:"prompt_tokens"`
			CompletionTokens *uint64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &completion); err != nil {
		return nil
	}

	return newTokenUsage(completion.Usage.PromptTokens, completion.Usage.CompletionTokens)
}

func responseUsage(body []byte) *tokenUsage {
	var response struct {
		Usage responseTokenCounts `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil
	}

	return newTokenUsage(response.Usage.InputTokens, response.Usage.OutputTokens)
}

func responseEventUsage(body []byte) *tokenUsage {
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
		return newTokenUsage(event.Response.Usage.InputTokens, event.Response.Usage.OutputTokens)
	default:
		return nil
	}
}

func newTokenUsage(inputTokens, outputTokens *uint64) *tokenUsage {
	if inputTokens == nil && outputTokens == nil {
		return nil
	}

	return &tokenUsage{inputTokens: inputTokens, outputTokens: outputTokens}
}

func eventData(event []byte) []byte {
	var data []byte
	for line := range bytes.SplitSeq(event, []byte{'\n'}) {
		field, value, _ := bytes.Cut(line, []byte{':'})
		if bytes.Equal(field, []byte("data")) {
			value = bytes.TrimPrefix(value, []byte{' '})
			data = append(data, value...)
			data = append(data, '\n')
		}
	}

	return data
}
