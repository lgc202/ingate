package translator

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/model/sse"
)

type usageTracker struct {
	io.ReadCloser

	decode     func([]byte) *TokenUsage
	splitter   *sse.Splitter
	stripUsage bool
	out        []byte
	eof        bool
	readErr    error
	usage      *TokenUsage
	body       []byte
	done       bool
}

func newUsageTracker(resp *http.Response, op Operation, stripInjectedUsage bool) *usageTracker {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil
	}

	if encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil
	}

	tracker := &usageTracker{ReadCloser: resp.Body}
	switch mediaType {
	case "application/json":
		if resp.ContentLength > sse.MaxEventBytes {
			return nil
		}

		switch op {
		case OpChatCompletions:
			tracker.decode = decodeChatCompletionUsage
		case OpMessages:
			tracker.decode = decodeAnthropicMessageUsage
		default:
			tracker.decode = decodeResponsesUsage
		}
	case "text/event-stream":
		switch op {
		case OpChatCompletions:
			tracker.decode = decodeChatCompletionUsage
			tracker.stripUsage = stripInjectedUsage
		case OpMessages:
			tracker.decode = decodeAnthropicEventUsage
		default:
			tracker.decode = decodeResponsesEventUsage
		}

		tracker.splitter = &sse.Splitter{}
	default:
		return nil
	}

	return tracker
}

func (r *usageTracker) Read(p []byte) (int, error) {
	if r.splitter != nil && r.stripUsage {
		return r.readFilteredSSE(p)
	}

	n, err := r.ReadCloser.Read(p)
	if r.splitter != nil {
		r.splitter.Feed(p[:n], nil, r.observeSSEEvent)
		if err == io.EOF {
			r.splitter.Finish(r.observeSSEEvent)
		}
	} else {
		r.observeJSON(p[:n], err == io.EOF)
	}

	return n, err
}

func (r *usageTracker) result() *TokenUsage {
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
			r.splitter.Feed(buf[:n], r.appendOut, r.filterSSEEvent)
		}

		if err != nil {
			r.splitter.Finish(r.filterSSEEvent)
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

func (r *usageTracker) observeSSEEvent(raw []byte, firstEvent, oversized bool) {
	if oversized || !bytes.Contains(raw, []byte(`"usage"`)) {
		return
	}

	if data := sse.ExtractData(raw, firstEvent); len(data) != 0 {
		if usage := r.decode(data); usage != nil {
			r.usage = mergeUsage(r.usage, usage)
		}
	}
}

func (r *usageTracker) filterSSEEvent(raw []byte, firstEvent, oversized bool) {
	if oversized {
		return
	}

	strip := false
	if bytes.Contains(raw, []byte(`"usage"`)) {
		if data := sse.ExtractData(raw, firstEvent); len(data) != 0 {
			if usage := r.decode(data); usage != nil {
				r.usage = mergeUsage(r.usage, usage)
			}

			strip = isUsageOnlyChatChunk(data)
		}
	}

	if !strip {
		r.out = append(r.out, raw...)
	}
}

func (r *usageTracker) observeJSON(chunk []byte, complete bool) {
	if r.done {
		return
	}

	if len(chunk) > sse.MaxEventBytes-len(r.body) {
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

func isUsageOnlyChatChunk(data []byte) bool {
	var chunk struct {
		Choices *[]json.RawMessage `json:"choices"`
		Usage   *openai.ChatUsage  `json:"usage"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return false
	}

	return chunk.Usage != nil &&
		(chunk.Usage.PromptTokens != nil || chunk.Usage.CompletionTokens != nil) &&
		chunk.Choices != nil && len(*chunk.Choices) == 0
}

func decodeChatCompletionUsage(body []byte) *TokenUsage {
	var completion struct {
		Usage *openai.ChatUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &completion); err != nil || completion.Usage == nil {
		return nil
	}

	return newTokenUsage(completion.Usage.PromptTokens, completion.Usage.CompletionTokens)
}

func decodeResponsesUsage(body []byte) *TokenUsage {
	var response struct {
		Usage *openai.ResponsesUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.Usage == nil {
		return nil
	}

	return newTokenUsage(response.Usage.InputTokens, response.Usage.OutputTokens)
}

func decodeResponsesEventUsage(body []byte) *TokenUsage {
	var event struct {
		Type     string `json:"type"`
		Response struct {
			Usage *openai.ResponsesUsage `json:"usage"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &event); err != nil || event.Response.Usage == nil {
		return nil
	}

	switch event.Type {
	case "response.completed", "response.incomplete", "response.failed":
		return newTokenUsage(event.Response.Usage.InputTokens, event.Response.Usage.OutputTokens)
	default:
		return nil
	}
}

func decodeAnthropicMessageUsage(body []byte) *TokenUsage {
	var message struct {
		Usage *anthropic.Usage `json:"usage"`
	}
	if err := json.Unmarshal(body, &message); err != nil || message.Usage == nil {
		return nil
	}

	return newTokenUsage(message.Usage.TotalInputTokens(), message.Usage.OutputTokens)
}

func decodeAnthropicEventUsage(body []byte) *TokenUsage {
	var event struct {
		Type    string           `json:"type"`
		Usage   *anthropic.Usage `json:"usage"`
		Message struct {
			Usage *anthropic.Usage `json:"usage"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return nil
	}

	switch event.Type {
	case "message_start":
		if event.Message.Usage == nil {
			return nil
		}

		return newTokenUsage(event.Message.Usage.TotalInputTokens(), event.Message.Usage.OutputTokens)
	case "message_delta":
		if event.Usage == nil {
			return nil
		}

		return newTokenUsage(event.Usage.TotalInputTokens(), event.Usage.OutputTokens)
	default:
		return nil
	}
}
