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

type responseTokenCounts struct {
	InputTokens  *uint64 `json:"input_tokens"`
	OutputTokens *uint64 `json:"output_tokens"`
}

type usageTracker struct {
	io.ReadCloser

	decode     func([]byte) *tokenUsage
	sse        *sseFrameSplitter
	stripUsage bool
	out        []byte
	eof        bool
	readErr    error
	usage      *tokenUsage
	body       []byte
	done       bool
}

// sseFrameSplitter 按 SSE 空行边界切分事件（兼容 \n、\r\n、\r），并限制单个事件的缓存大小。
// 观测模式下直接零拷贝透传字节；过滤模式下按完整事件决定是否剥离网关注入的纯用量尾块。
type sseFrameSplitter struct {
	pending     []byte
	started     bool
	hasLineData bool
	skipLF      bool
	blankCR     bool
	oversized   bool
}

// newUsageTracker 包装成功响应的 Body；返回 nil 时调用方直接读取原始 Body。
// 当 stripInjectedUsage 为 true 且响应为 Chat Completions SSE 时，提取用量并移除网关注入的纯用量尾块。
func newUsageTracker(response *http.Response, operation usageOperation, stripInjectedUsage bool) *usageTracker {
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
			reader.stripUsage = stripInjectedUsage
		}

		reader.sse = &sseFrameSplitter{}
	default:
		return nil
	}

	return reader
}

func (u *tokenUsage) total() int64 {
	var total uint64
	if u.inputTokens != nil {
		total += *u.inputTokens
	}

	if u.outputTokens != nil {
		total += *u.outputTokens
	}

	return int64(total)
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
	if r.sse != nil && r.stripUsage {
		return r.readFilteredSSE(p)
	}

	n, err := r.ReadCloser.Read(p)
	if r.sse != nil {
		r.sse.feed(p[:n], nil, r.observeSSEEvent)
		if err == io.EOF {
			r.sse.finish(r.observeSSEEvent)
		}
	} else {
		r.observeJSON(p[:n], err == io.EOF)
	}

	return n, err
}

func (r *usageTracker) result() *tokenUsage {
	return r.usage
}

func (r *usageTracker) readFilteredSSE(p []byte) (int, error) {
	if len(r.out) > 0 {
		return r.drainOut(p), nil
	}

	if r.eof {
		return 0, r.readErr
	}

	var buf [4096]byte
	for len(r.out) == 0 && !r.eof {
		n, err := r.ReadCloser.Read(buf[:])
		if n > 0 {
			r.sse.feed(buf[:n], r.appendOut, r.filterSSEEvent)
		}

		if err != nil {
			r.sse.finish(r.filterSSEEvent)
			r.eof = true
			r.readErr = err
		}
	}

	if len(r.out) > 0 {
		return r.drainOut(p), nil
	}

	return 0, r.readErr
}

func (r *usageTracker) drainOut(p []byte) int {
	n := copy(p, r.out)
	if n == len(r.out) {
		r.out = r.out[:0]
	} else {
		r.out = r.out[n:]
	}

	return n
}

func (r *usageTracker) appendOut(data []byte) {
	r.out = append(r.out, data...)
}

func (r *usageTracker) observeSSEEvent(raw []byte, oversized bool) {
	if oversized {
		return
	}

	if data := extractUsageEventData(raw, !r.sse.started); len(data) != 0 {
		if usage := r.decode(data); usage != nil {
			r.usage = usage
		}
	}
}

func (r *usageTracker) filterSSEEvent(raw []byte, oversized bool) {
	if oversized {
		return
	}

	strip := false
	if data := extractUsageEventData(raw, !r.sse.started); len(data) != 0 {
		if usage := r.decode(data); usage != nil {
			r.usage = usage
		}

		strip = isUsageOnlyChatChunk(data)
	}

	if !strip {
		r.out = append(r.out, raw...)
	}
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

func (s *sseFrameSplitter) feed(chunk []byte, onOverflow func([]byte), onEvent func([]byte, bool)) {
	for len(chunk) > 0 {
		if s.blankCR {
			s.blankCR = false
			if chunk[0] == '\n' {
				s.appendBytes(chunk[:1], onOverflow)
				chunk = chunk[1:]
			}

			s.emit(onEvent)
			continue
		}

		if s.skipLF {
			s.skipLF = false
			if chunk[0] == '\n' {
				s.appendBytes(chunk[:1], onOverflow)
				chunk = chunk[1:]
				continue
			}
		}

		end := bytes.IndexAny(chunk, "\r\n")
		if end < 0 {
			s.appendBytes(chunk, onOverflow)
			s.hasLineData = true

			return
		}

		sep := chunk[end]
		if end == 0 && !s.hasLineData {
			s.appendBytes(chunk[:1], onOverflow)
			chunk = chunk[1:]
			if sep == '\r' {
				s.blankCR = true
			} else {
				s.emit(onEvent)
			}

			continue
		}

		s.appendBytes(chunk[:end+1], onOverflow)
		s.hasLineData = false
		chunk = chunk[end+1:]
		if sep == '\r' {
			s.skipLF = true
		}
	}
}

func (s *sseFrameSplitter) finish(onEvent func([]byte, bool)) {
	if len(s.pending) > 0 || s.oversized {
		s.emit(onEvent)
	}
}

func (s *sseFrameSplitter) appendBytes(data []byte, onOverflow func([]byte)) {
	if s.oversized {
		if onOverflow != nil {
			onOverflow(data)
		}

		return
	}

	if len(data) > maxUsageCaptureBytes-len(s.pending) {
		if onOverflow != nil {
			onOverflow(s.pending)
			onOverflow(data)
		}

		s.pending = s.pending[:0]
		s.oversized = true

		return
	}

	s.pending = append(s.pending, data...)
}

func (s *sseFrameSplitter) emit(onEvent func([]byte, bool)) {
	onEvent(s.pending, s.oversized)
	s.pending = s.pending[:0]
	s.oversized = false
	s.started = true
}

func extractUsageEventData(raw []byte, firstEvent bool) []byte {
	if !bytes.Contains(raw, []byte(`"usage"`)) {
		return nil
	}

	event := raw
	if firstEvent {
		event = bytes.TrimPrefix(event, []byte("\uFEFF"))
	}

	normalized := bytes.ReplaceAll(event, []byte("\r\n"), []byte("\n"))
	normalized = bytes.ReplaceAll(normalized, []byte("\r"), []byte("\n"))

	return eventData(normalized)
}

func isUsageOnlyChatChunk(data []byte) bool {
	var chunk struct {
		Choices *[]json.RawMessage `json:"choices"`
		Usage   *struct {
			PromptTokens     *uint64 `json:"prompt_tokens"`
			CompletionTokens *uint64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return false
	}

	return chunk.Usage != nil &&
		(chunk.Usage.PromptTokens != nil || chunk.Usage.CompletionTokens != nil) &&
		chunk.Choices != nil && len(*chunk.Choices) == 0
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
