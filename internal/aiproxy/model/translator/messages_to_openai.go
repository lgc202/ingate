package translator

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/httpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/model/sse"
)

type messagesToOpenAI struct{}

type openAIToAnthropicStream struct {
	src            io.ReadCloser
	splitter       sse.Splitter
	out            []byte
	eof            bool
	readErr        error
	requestedModel string
	messageID      string
	model          string
	started        bool
	finished       bool
	activeBlock    string
	activeIndex    int
	activeToolIdx  int
	nextBlockIndex int
	stopReason     string
	collectedUsage *TokenUsage
}

func (messagesToOpenAI) PrepareRequest(params RequestParams) (OutboundSpec, error) {
	body, stream, err := encodeAnthropicAsChat(params.Envelope.RawBody, params.UpstreamModel)
	if err != nil {
		return OutboundSpec{}, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}

	accept := []string{"application/json"}
	if stream {
		accept = []string{"text/event-stream"}
	}

	return OutboundSpec{
		Path:   "chat/completions",
		Body:   body,
		Accept: accept,
	}, nil
}

func (messagesToOpenAI) WrapResponse(resp *http.Response, params ResponseParams) (func() *TokenUsage, error) {
	if !httpproxy.IdentityEncoding(resp.Header) {
		return nil, nil
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if mediaType == "application/json" {
			translateOpenAIErrorToAnthropic(resp)
		}

		return nil, nil
	}

	switch mediaType {
	case "application/json":
		return translateOpenAIJSONToAnthropic(resp, params.RequestedModel)
	case "text/event-stream":
		stream := &openAIToAnthropicStream{
			src:            resp.Body,
			requestedModel: params.RequestedModel,
			activeToolIdx:  -1,
		}
		resp.Body = stream
		resp.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1

		return stream.usage, nil
	default:
		return nil, nil
	}
}

func (s *openAIToAnthropicStream) Read(p []byte) (int, error) {
	if len(s.out) > 0 {
		return s.drainOut(p), nil
	}

	if s.eof {
		return 0, s.readErr
	}

	var buf [4096]byte
	for len(s.out) == 0 && !s.eof {
		n, err := s.src.Read(buf[:])
		if n > 0 {
			s.splitter.Feed(buf[:n], nil, s.handleEvent)
		}

		if err != nil {
			s.splitter.Finish(s.handleEvent)
			if err == io.EOF && s.started && !s.finished {
				s.emitFinish()
			}

			s.eof = true
			s.readErr = err
		}
	}

	if len(s.out) > 0 {
		return s.drainOut(p), nil
	}

	return 0, s.readErr
}

func (s *openAIToAnthropicStream) Close() error {
	return s.src.Close()
}

func (s *openAIToAnthropicStream) usage() *TokenUsage {
	return s.collectedUsage
}

func (s *openAIToAnthropicStream) drainOut(p []byte) int {
	n := copy(p, s.out)
	if n == len(s.out) {
		s.out = s.out[:0]
	} else {
		s.out = s.out[n:]
	}

	return n
}

func (s *openAIToAnthropicStream) handleEvent(raw []byte, firstEvent, oversized bool) {
	if oversized {
		return
	}

	data := bytes.TrimSpace(sse.ExtractData(raw, firstEvent))
	if len(data) == 0 {
		return
	}

	if bytes.Equal(data, []byte("[DONE]")) {
		if s.started && !s.finished {
			s.emitFinish()
		}

		return
	}

	var chunk openai.ChatChunk
	if err := json.Unmarshal(data, &chunk); err != nil {
		return
	}

	if chunk.Usage != nil {
		s.collectedUsage = mergeUsage(s.collectedUsage, newTokenUsage(chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens))
	}

	if !s.started {
		s.messageID = cmp.Or(chunk.ID, randomID("msg_"))
		s.model = cmp.Or(chunk.Model, s.requestedModel)
		s.emitStart()
	}

	if len(chunk.Choices) == 0 {
		return
	}

	choice := chunk.Choices[0]
	if choice.Delta.ReasoningContent != "" {
		s.ensureBlock("thinking", -1, "", "")
		s.emitSSE("content_block_delta", anthropic.StreamEvent{
			Type:  "content_block_delta",
			Index: s.activeIndex,
			Delta: &anthropic.StreamDelta{Type: "thinking_delta", Thinking: choice.Delta.ReasoningContent},
		})
	}

	if choice.Delta.Content != nil && *choice.Delta.Content != "" {
		s.ensureBlock("text", -1, "", "")
		s.emitSSE("content_block_delta", anthropic.StreamEvent{
			Type:  "content_block_delta",
			Index: s.activeIndex,
			Delta: &anthropic.StreamDelta{Type: "text_delta", Text: *choice.Delta.Content},
		})
	}

	for _, call := range choice.Delta.ToolCalls {
		s.ensureBlock("tool_use", call.Index, call.ID, call.Function.Name)
		if call.Function.Arguments != "" {
			s.emitSSE("content_block_delta", anthropic.StreamEvent{
				Type:  "content_block_delta",
				Index: s.activeIndex,
				Delta: &anthropic.StreamDelta{Type: "input_json_delta", PartialJSON: call.Function.Arguments},
			})
		}
	}

	if choice.FinishReason != nil && *choice.FinishReason != "" {
		s.stopReason = mapOpenAIFinishReason(*choice.FinishReason)
	}
}

func (s *openAIToAnthropicStream) emitStart() {
	s.started = true
	var zero uint64
	s.emitSSE("message_start", anthropic.StreamEvent{
		Type: "message_start",
		Message: &anthropic.MessageResponse{
			ID:      s.messageID,
			Type:    "message",
			Role:    "assistant",
			Model:   s.model,
			Content: []anthropic.ContentBlock{},
			Usage:   &anthropic.Usage{InputTokens: &zero, OutputTokens: &zero},
		},
	})
}

func (s *openAIToAnthropicStream) ensureBlock(kind string, toolIdx int, toolID, toolName string) {
	if s.activeBlock == kind && (kind != "tool_use" || s.activeToolIdx == toolIdx) {
		return
	}

	s.closeActiveBlock()
	idx := s.nextBlockIndex
	s.nextBlockIndex++
	s.activeBlock = kind
	s.activeIndex = idx
	s.activeToolIdx = toolIdx

	empty := ""
	var startBlock *anthropic.StreamStartBlock
	switch kind {
	case "thinking":
		startBlock = &anthropic.StreamStartBlock{Type: "thinking", Thinking: &empty}
	case "text":
		startBlock = &anthropic.StreamStartBlock{Type: "text", Text: &empty}
	case "tool_use":
		startBlock = &anthropic.StreamStartBlock{
			Type:  "tool_use",
			ID:    cmp.Or(toolID, randomID("toolu_")),
			Name:  toolName,
			Input: json.RawMessage(`{}`),
		}
	}

	s.emitSSE("content_block_start", anthropic.StreamEvent{
		Type:         "content_block_start",
		Index:        idx,
		ContentBlock: startBlock,
	})
}

func (s *openAIToAnthropicStream) closeActiveBlock() {
	if s.activeBlock == "" {
		return
	}

	s.emitSSE("content_block_stop", anthropic.StreamEvent{
		Type:  "content_block_stop",
		Index: s.activeIndex,
	})
	s.activeBlock = ""
	s.activeToolIdx = -1
}

func (s *openAIToAnthropicStream) emitFinish() {
	s.finished = true
	s.closeActiveBlock()

	stopReason := cmp.Or(s.stopReason, "end_turn")
	usage := buildAnthropicUsage(s.collectedUsage)
	if usage == nil {
		var zero uint64
		usage = &anthropic.Usage{OutputTokens: &zero}
	}

	s.emitSSE("message_delta", anthropic.StreamEvent{
		Type:  "message_delta",
		Delta: &anthropic.StreamDelta{StopReason: &stopReason},
		Usage: usage,
	})
	s.emitSSE("message_stop", anthropic.StreamEvent{Type: "message_stop"})
}

func (s *openAIToAnthropicStream) emitSSE(eventName string, payload anthropic.StreamEvent) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}

	s.out = append(s.out, "event: "...)
	s.out = append(s.out, eventName...)
	s.out = append(s.out, "\ndata: "...)
	s.out = append(s.out, encoded...)
	s.out = append(s.out, "\n\n"...)
}

func encodeAnthropicAsChat(body []byte, upstreamModel string) ([]byte, bool, error) {
	var src anthropic.MessageRequest
	if err := json.Unmarshal(body, &src); err != nil {
		return nil, false, fmt.Errorf("decode anthropic message request: %w", err)
	}

	if len(src.Messages) == 0 {
		return nil, false, errors.New("messages must be a nonempty array")
	}

	messages, err := translateAnthropicMessages(src.System, src.Messages)
	if err != nil {
		return nil, false, err
	}

	var maxTokens *int
	if src.MaxTokens > 0 {
		maxTokens = &src.MaxTokens
	}

	var stop json.RawMessage
	if len(src.StopSequences) > 0 {
		stop, err = json.Marshal(src.StopSequences)
		if err != nil {
			return nil, false, err
		}
	}

	tools := translateAnthropicTools(src.Tools)
	toolChoice, err := translateAnthropicToolChoice(src.ToolChoice)
	if err != nil {
		return nil, false, err
	}

	var streamOptions *openai.StreamOptions
	if src.Stream {
		// 主动请求上游返回流式用量块，供 Anthropic message_delta 与配额记账使用。
		streamOptions = &openai.StreamOptions{IncludeUsage: true}
	}

	dst := openai.ChatRequest{
		Model:         upstreamModel,
		Messages:      messages,
		MaxTokens:     maxTokens,
		Temperature:   src.Temperature,
		TopP:          src.TopP,
		Stop:          stop,
		Stream:        src.Stream,
		StreamOptions: streamOptions,
		Tools:         tools,
		ToolChoice:    toolChoice,
	}

	encoded, err := json.Marshal(dst)
	if err != nil {
		return nil, false, fmt.Errorf("encode chat completions request: %w", err)
	}

	return encoded, src.Stream, nil
}

func translateAnthropicMessages(system anthropic.SystemPrompt, messages []anthropic.Message) ([]openai.ChatMessage, error) {
	var out []openai.ChatMessage
	if sysText := system.Text(); sysText != "" {
		encoded, _ := json.Marshal(sysText)
		out = append(out, openai.ChatMessage{Role: "system", Content: encoded})
	}

	for _, msg := range messages {
		switch msg.Role {
		case "user":
			userMsgs, err := translateAnthropicUserMessage(msg.Content)
			if err != nil {
				return nil, err
			}

			out = append(out, userMsgs...)
		case "assistant":
			assistantMsg, err := translateAnthropicAssistantMessage(msg.Content)
			if err != nil {
				return nil, err
			}

			out = append(out, assistantMsg)
		default:
			return nil, fmt.Errorf("unsupported anthropic role %q", msg.Role)
		}
	}

	return out, nil
}

func translateAnthropicUserMessage(blocks anthropic.MessageContent) ([]openai.ChatMessage, error) {
	var toolMsgs []openai.ChatMessage
	var parts []openai.ContentPart
	hasImage := false

	for _, block := range blocks {
		switch {
		case block.ToolResult != nil:
			encoded, _ := json.Marshal(string(block.ToolResult.Content))
			toolMsgs = append(toolMsgs, openai.ChatMessage{
				Role:       "tool",
				ToolCallID: block.ToolResult.ToolUseID,
				Content:    encoded,
			})
		case block.Text != nil:
			parts = append(parts, openai.ContentPart{Type: "text", Text: block.Text.Text})
		case block.Image != nil:
			hasImage = true
			imgURL, err := formatOpenAIImageURL(block.Image.Source)
			if err != nil {
				return nil, err
			}

			parts = append(parts, openai.ContentPart{
				Type:     "image_url",
				ImageURL: &openai.ImageURL{URL: imgURL},
			})
		}
	}

	if len(parts) == 0 {
		return toolMsgs, nil
	}

	var content json.RawMessage
	if !hasImage {
		var buf strings.Builder
		for _, part := range parts {
			buf.WriteString(part.Text)
		}

		content, _ = json.Marshal(buf.String())
	} else {
		var err error
		content, err = json.Marshal(parts)
		if err != nil {
			return nil, err
		}
	}

	return append(toolMsgs, openai.ChatMessage{Role: "user", Content: content}), nil
}

func formatOpenAIImageURL(src anthropic.ImageSource) (string, error) {
	switch src.Type {
	case "base64":
		if src.MediaType == "" || src.Data == "" {
			return "", errors.New("anthropic base64 image requires media_type and data")
		}

		return "data:" + src.MediaType + ";base64," + src.Data, nil
	case "url":
		if src.URL == "" {
			return "", errors.New("anthropic url image requires url")
		}

		return src.URL, nil
	default:
		return "", fmt.Errorf("unsupported anthropic image source type %q", src.Type)
	}
}

func translateAnthropicAssistantMessage(blocks anthropic.MessageContent) (openai.ChatMessage, error) {
	var textBuf strings.Builder
	var toolCalls []openai.ToolCall

	for _, block := range blocks {
		switch {
		case block.Text != nil:
			textBuf.WriteString(block.Text.Text)
		case block.ToolUse != nil:
			args := "{}"
			if len(block.ToolUse.Input) > 0 && string(block.ToolUse.Input) != "null" {
				args = string(block.ToolUse.Input)
			}

			toolCalls = append(toolCalls, openai.ToolCall{
				ID:   block.ToolUse.ID,
				Type: "function",
				Function: openai.ToolCallFunction{
					Name:      block.ToolUse.Name,
					Arguments: args,
				},
			})
		}
	}

	msg := openai.ChatMessage{Role: "assistant", ToolCalls: toolCalls}
	if text := textBuf.String(); text != "" || len(toolCalls) == 0 {
		msg.Content, _ = json.Marshal(text)
	}

	return msg, nil
}

func translateAnthropicTools(tools []anthropic.Tool) []openai.Tool {
	if len(tools) == 0 {
		return nil
	}

	out := make([]openai.Tool, 0, len(tools))
	for _, tool := range tools {
		out = append(out, openai.Tool{
			Type: "function",
			Function: openai.ToolFunction{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  tool.InputSchema,
			},
		})
	}

	return out
}

func translateAnthropicToolChoice(choice *anthropic.ToolChoice) (json.RawMessage, error) {
	if choice == nil {
		return nil, nil
	}

	switch choice.Type {
	case "auto":
		return json.RawMessage(`"auto"`), nil
	case "any":
		return json.RawMessage(`"required"`), nil
	case "none":
		return json.RawMessage(`"none"`), nil
	case "tool":
		if choice.Name == "" {
			return nil, errors.New("tool_choice of type tool requires name")
		}

		encoded, err := json.Marshal(map[string]any{
			"type":     "function",
			"function": map[string]string{"name": choice.Name},
		})
		if err != nil {
			return nil, err
		}

		return encoded, nil
	default:
		return nil, fmt.Errorf("unsupported anthropic tool_choice type %q", choice.Type)
	}
}

func translateOpenAIErrorToAnthropic(resp *http.Response) {
	body := resp.Body
	defer func() { _ = body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(body, sse.MaxEventBytes))
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	var parsed openai.ErrorResponse
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Error.Message == "" {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	converted, err := json.Marshal(anthropic.ErrorResponse{
		Type: "error",
		Error: anthropic.ErrorEntry{
			Type:    anthropic.ErrorTypeForStatus(resp.StatusCode),
			Message: parsed.Error.Message,
		},
	})
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	replaceResponseBody(resp, converted)
}

func translateOpenAIJSONToAnthropic(resp *http.Response, requestedModel string) (func() *TokenUsage, error) {
	body := resp.Body
	defer func() { _ = body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(body, maxTranslatedResponseBytes+1))
	if err != nil || len(raw) > maxTranslatedResponseBytes {
		return nil, ErrUpstreamResponse
	}

	var chat openai.ChatResponse
	if err := json.Unmarshal(raw, &chat); err != nil {
		return nil, ErrUpstreamResponse
	}

	var content []anthropic.ContentBlock
	stopReason := "end_turn"
	if len(chat.Choices) > 0 {
		choice := chat.Choices[0]
		if choice.Message.ReasoningContent != "" {
			content = append(content, anthropic.NewThinkingBlock(choice.Message.ReasoningContent))
		}

		if choice.Message.Content != nil && *choice.Message.Content != "" {
			content = append(content, anthropic.NewTextBlock(*choice.Message.Content))
		}

		for _, call := range choice.Message.ToolCalls {
			input := json.RawMessage(`{}`)
			if trimmed := strings.TrimSpace(call.Function.Arguments); trimmed != "" && json.Valid([]byte(trimmed)) {
				input = json.RawMessage(trimmed)
			}

			content = append(content, anthropic.NewToolUseBlock(
				cmp.Or(call.ID, randomID("toolu_")),
				call.Function.Name,
				input,
			))
		}

		stopReason = mapOpenAIFinishReason(choice.FinishReason)
	}

	if content == nil {
		content = []anthropic.ContentBlock{}
	}

	var usage *TokenUsage
	if chat.Usage != nil {
		usage = newTokenUsage(chat.Usage.PromptTokens, chat.Usage.CompletionTokens)
	}

	out := anthropic.MessageResponse{
		ID:         cmp.Or(chat.ID, randomID("msg_")),
		Type:       "message",
		Role:       "assistant",
		Model:      cmp.Or(chat.Model, requestedModel),
		Content:    content,
		StopReason: &stopReason,
		Usage:      buildAnthropicUsage(usage),
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}

	replaceResponseBody(resp, encoded)

	return func() *TokenUsage { return usage }, nil
}

func mapOpenAIFinishReason(reason string) string {
	switch reason {
	case "stop":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	case "content_filter":
		return "refusal"
	default:
		return "end_turn"
	}
}

func buildAnthropicUsage(usage *TokenUsage) *anthropic.Usage {
	if usage == nil {
		return nil
	}

	return &anthropic.Usage{
		InputTokens:  usage.InputTokens,
		OutputTokens: usage.OutputTokens,
	}
}
