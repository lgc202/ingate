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
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/httpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/aiproxy/model/schema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/model/sse"
)

type chatToAnthropic struct{}

type chatToAnthropicState struct {
	includeStreamUsage bool
}

type anthropicToOpenAIStream struct {
	src                io.ReadCloser
	splitter           sse.Splitter
	out                []byte
	eof                bool
	readErr            error
	requestedModel     string
	includeStreamUsage bool
	messageID          string
	model              string
	created            int64
	toolIndices        map[int]int
	nextToolIndex      int
	collectedUsage     *TokenUsage
	doneSent           bool
}

func (chatToAnthropic) PrepareRequest(params RequestParams) (OutboundSpec, error) {
	body, includeStreamUsage, stream, err := encodeChatAsAnthropic(params.Envelope.RawBody, params.UpstreamModel)
	if err != nil {
		return OutboundSpec{}, fmt.Errorf("%w: %w", ErrInvalidRequest, err)
	}

	accept := []string{"application/json"}
	if stream {
		accept = []string{"text/event-stream"}
	}

	headers := make(http.Header, 1)
	headers.Set("anthropic-version", anthropic.DefaultVersion)

	return OutboundSpec{
		Path:    "messages",
		Body:    body,
		Accept:  accept,
		Headers: headers,
		State:   chatToAnthropicState{includeStreamUsage: includeStreamUsage},
	}, nil
}

func (chatToAnthropic) WrapResponse(resp *http.Response, params ResponseParams) (func() *TokenUsage, error) {
	if !httpproxy.IdentityEncoding(resp.Header) {
		return nil, nil
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if mediaType == "application/json" {
			translateAnthropicErrorToOpenAI(resp)
		}

		return nil, nil
	}

	state, _ := params.State.(chatToAnthropicState)
	switch mediaType {
	case "application/json":
		return translateAnthropicJSONToOpenAI(resp, params.RequestedModel)
	case "text/event-stream":
		stream := &anthropicToOpenAIStream{
			src:                resp.Body,
			requestedModel:     params.RequestedModel,
			includeStreamUsage: state.includeStreamUsage,
			created:            time.Now().Unix(),
			toolIndices:        make(map[int]int),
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

func (s *anthropicToOpenAIStream) Read(p []byte) (int, error) {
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
			s.eof = true
			s.readErr = err
		}
	}

	if len(s.out) > 0 {
		return s.drainOut(p), nil
	}

	return 0, s.readErr
}

func (s *anthropicToOpenAIStream) Close() error {
	return s.src.Close()
}

func (s *anthropicToOpenAIStream) usage() *TokenUsage {
	return s.collectedUsage
}

func (s *anthropicToOpenAIStream) drainOut(p []byte) int {
	n := copy(p, s.out)
	if n == len(s.out) {
		s.out = s.out[:0]
	} else {
		s.out = s.out[n:]
	}

	return n
}

func (s *anthropicToOpenAIStream) handleEvent(raw []byte, firstEvent, oversized bool) {
	if oversized {
		return
	}

	data := sse.ExtractData(raw, firstEvent)
	if len(data) == 0 {
		return
	}

	var event anthropic.StreamEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return
	}

	switch event.Type {
	case "message_start":
		if event.Message != nil {
			s.messageID = cmp.Or(event.Message.ID, randomID("chatcmpl-"))
			s.model = cmp.Or(event.Message.Model, s.requestedModel)
			if event.Message.Usage != nil {
				s.collectedUsage = mergeUsage(s.collectedUsage, newTokenUsage(event.Message.Usage.TotalInputTokens(), event.Message.Usage.OutputTokens))
			}
		}

		empty := ""
		s.emitChunk(openai.StreamDelta{Role: "assistant", Content: &empty}, nil)
	case "content_block_start":
		if event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" {
			idx := s.nextToolIndex
			s.nextToolIndex++
			s.toolIndices[event.Index] = idx
			s.emitChunk(openai.StreamDelta{
				ToolCalls: []openai.ToolCallDelta{{
					Index: idx,
					ID:    event.ContentBlock.ID,
					Type:  "function",
					Function: openai.ToolCallDeltaFunction{
						Name: event.ContentBlock.Name,
					},
				}},
			}, nil)
		}
	case "content_block_delta":
		if event.Delta == nil {
			return
		}

		switch event.Delta.Type {
		case "text_delta":
			text := event.Delta.Text
			s.emitChunk(openai.StreamDelta{Content: &text}, nil)
		case "thinking_delta":
			s.emitChunk(openai.StreamDelta{ReasoningContent: event.Delta.Thinking}, nil)
		case "input_json_delta":
			if idx, ok := s.toolIndices[event.Index]; ok {
				s.emitChunk(openai.StreamDelta{
					ToolCalls: []openai.ToolCallDelta{{
						Index:    idx,
						Function: openai.ToolCallDeltaFunction{Arguments: event.Delta.PartialJSON},
					}},
				}, nil)
			}
		}
	case "message_delta":
		if event.Usage != nil {
			s.collectedUsage = mergeUsage(s.collectedUsage, newTokenUsage(event.Usage.TotalInputTokens(), event.Usage.OutputTokens))
		}

		if event.Delta != nil && event.Delta.StopReason != nil && *event.Delta.StopReason != "" {
			reason := mapAnthropicStopReason(*event.Delta.StopReason)
			s.emitChunk(openai.StreamDelta{}, &reason)
		}
	case "message_stop":
		if s.includeStreamUsage {
			if body := buildOpenAIUsage(s.collectedUsage); body != nil {
				s.emitRawChunk(openai.ChatChunk{
					ID:      s.chunkID(),
					Object:  "chat.completion.chunk",
					Created: s.created,
					Model:   s.chunkModel(),
					Choices: []openai.StreamChoice{},
					Usage:   body,
				})
			}
		}

		if !s.doneSent {
			s.out = append(s.out, "data: [DONE]\n\n"...)
			s.doneSent = true
		}
	}
}

func (s *anthropicToOpenAIStream) chunkID() string {
	if s.messageID == "" {
		s.messageID = randomID("chatcmpl-")
	}

	return s.messageID
}

func (s *anthropicToOpenAIStream) chunkModel() string {
	return cmp.Or(s.model, s.requestedModel)
}

func (s *anthropicToOpenAIStream) emitChunk(delta openai.StreamDelta, finishReason *string) {
	s.emitRawChunk(openai.ChatChunk{
		ID:      s.chunkID(),
		Object:  "chat.completion.chunk",
		Created: s.created,
		Model:   s.chunkModel(),
		Choices: []openai.StreamChoice{{
			Index:        0,
			Delta:        delta,
			FinishReason: finishReason,
		}},
	})
}

func (s *anthropicToOpenAIStream) emitRawChunk(chunk openai.ChatChunk) {
	encoded, err := json.Marshal(chunk)
	if err != nil {
		return
	}

	s.out = append(s.out, "data: "...)
	s.out = append(s.out, encoded...)
	s.out = append(s.out, "\n\n"...)
}

func encodeChatAsAnthropic(body []byte, upstreamModel string) ([]byte, bool, bool, error) {
	var src openai.ChatRequest
	if err := json.Unmarshal(body, &src); err != nil {
		return nil, false, false, fmt.Errorf("decode chat completions request: %w", err)
	}

	if len(src.Messages) == 0 {
		return nil, false, false, errors.New("messages must be a nonempty array")
	}

	system, messages, err := translateChatMessages(src.Messages)
	if err != nil {
		return nil, false, false, err
	}

	if len(messages) == 0 {
		return nil, false, false, errors.New("at least one non-system message is required")
	}

	maxTokens := anthropic.DefaultMaxTokens
	switch {
	case src.MaxCompletionTokens != nil:
		if *src.MaxCompletionTokens <= 0 {
			return nil, false, false, errors.New("max_completion_tokens must be positive")
		}

		maxTokens = *src.MaxCompletionTokens
	case src.MaxTokens != nil:
		if *src.MaxTokens <= 0 {
			return nil, false, false, errors.New("max_tokens must be positive")
		}

		maxTokens = *src.MaxTokens
	}

	stopSequences, err := translateStopSequences(src.Stop)
	if err != nil {
		return nil, false, false, err
	}

	tools, err := translateOpenAITools(src.Tools)
	if err != nil {
		return nil, false, false, err
	}

	toolChoice, err := translateOpenAIToolChoice(src.ToolChoice)
	if err != nil {
		return nil, false, false, err
	}

	dst := anthropic.MessageRequest{
		Model:         upstreamModel,
		MaxTokens:     maxTokens,
		System:        system,
		Messages:      messages,
		Temperature:   src.Temperature,
		TopP:          src.TopP,
		StopSequences: stopSequences,
		Stream:        src.Stream,
		Tools:         tools,
		ToolChoice:    toolChoice,
	}

	encoded, err := json.Marshal(dst)
	if err != nil {
		return nil, false, false, fmt.Errorf("encode anthropic message request: %w", err)
	}

	includeStreamUsage := src.Stream && src.StreamOptions != nil && src.StreamOptions.IncludeUsage

	return encoded, includeStreamUsage, src.Stream, nil
}

func translateChatMessages(messages []openai.ChatMessage) (anthropic.SystemPrompt, []anthropic.Message, error) {
	var system anthropic.SystemPrompt
	var out []anthropic.Message

	for _, msg := range messages {
		switch msg.Role {
		case "system", "developer":
			text, err := extractOpenAITextContent(msg.Content)
			if err != nil {
				return nil, nil, fmt.Errorf("decode %s message content: %w", msg.Role, err)
			}

			if text != "" {
				system = append(system, anthropic.TextBlock{Type: "text", Text: text})
			}
		case "user":
			blocks, err := translateOpenAIUserContent(msg.Content)
			if err != nil {
				return nil, nil, err
			}

			out = appendAnthropicMessage(out, "user", blocks)
		case "assistant":
			blocks, err := translateOpenAIAssistantContent(msg)
			if err != nil {
				return nil, nil, err
			}

			out = appendAnthropicMessage(out, "assistant", blocks)
		case "tool":
			if msg.ToolCallID == "" {
				return nil, nil, errors.New("tool message requires tool_call_id")
			}

			content, err := extractOpenAITextContent(msg.Content)
			if err != nil {
				return nil, nil, fmt.Errorf("decode tool message content: %w", err)
			}

			out = appendAnthropicMessage(out, "user", []anthropic.ContentBlock{
				anthropic.NewToolResultBlock(msg.ToolCallID, content),
			})
		default:
			return nil, nil, fmt.Errorf("unsupported message role %q", msg.Role)
		}
	}

	return system, out, nil
}

func appendAnthropicMessage(messages []anthropic.Message, role string, blocks []anthropic.ContentBlock) []anthropic.Message {
	if len(blocks) == 0 {
		return messages
	}

	if n := len(messages); n > 0 && messages[n-1].Role == role {
		messages[n-1].Content = append(messages[n-1].Content, blocks...)

		return messages
	}

	return append(messages, anthropic.Message{Role: role, Content: anthropic.MessageContent(blocks)})
}

func extractOpenAITextContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	var parts []openai.ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", err
	}

	var buf strings.Builder
	for _, part := range parts {
		if part.Type == "text" {
			buf.WriteString(part.Text)
		}
	}

	return buf.String(), nil
}

func translateOpenAIUserContent(raw json.RawMessage) ([]anthropic.ContentBlock, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return []anthropic.ContentBlock{anthropic.NewTextBlock(text)}, nil
	}

	var parts []openai.ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("decode user content: %w", err)
	}

	blocks := make([]anthropic.ContentBlock, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text":
			blocks = append(blocks, anthropic.NewTextBlock(part.Text))
		case "image_url":
			if part.ImageURL == nil || part.ImageURL.URL == "" {
				return nil, errors.New("image_url part requires url")
			}

			source, err := parseImageSource(part.ImageURL.URL)
			if err != nil {
				return nil, err
			}

			blocks = append(blocks, anthropic.NewImageBlock(source))
		default:
			return nil, fmt.Errorf("unsupported user content part type %q", part.Type)
		}
	}

	return blocks, nil
}

func parseImageSource(rawURL string) (anthropic.ImageSource, error) {
	if rest, ok := strings.CutPrefix(rawURL, "data:"); ok {
		meta, data, found := strings.Cut(rest, ",")
		if !found {
			return anthropic.ImageSource{}, errors.New("invalid data URI image_url")
		}

		mediaType, isBase64 := strings.CutSuffix(meta, ";base64")
		if !isBase64 || mediaType == "" || data == "" {
			return anthropic.ImageSource{}, errors.New("data URI image_url must be base64 encoded")
		}

		return anthropic.ImageSource{Type: "base64", MediaType: mediaType, Data: data}, nil
	}

	return anthropic.ImageSource{Type: "url", URL: rawURL}, nil
}

func translateOpenAIAssistantContent(msg openai.ChatMessage) ([]anthropic.ContentBlock, error) {
	var blocks []anthropic.ContentBlock
	text, err := extractOpenAITextContent(msg.Content)
	if err != nil {
		return nil, fmt.Errorf("decode assistant content: %w", err)
	}

	if text != "" {
		blocks = append(blocks, anthropic.NewTextBlock(text))
	}

	for _, call := range msg.ToolCalls {
		if call.Type != "" && call.Type != "function" {
			return nil, fmt.Errorf("unsupported tool_call type %q", call.Type)
		}

		input := json.RawMessage(`{}`)
		if trimmed := strings.TrimSpace(call.Function.Arguments); trimmed != "" {
			if !json.Valid([]byte(trimmed)) {
				return nil, fmt.Errorf("tool_call %q arguments must be valid JSON", call.Function.Name)
			}

			input = json.RawMessage(trimmed)
		}

		blocks = append(blocks, anthropic.NewToolUseBlock(call.ID, call.Function.Name, input))
	}

	return blocks, nil
}

func translateStopSequences(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if single == "" {
			return nil, nil
		}

		return []string{single}, nil
	}

	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode stop: %w", err)
	}

	return list, nil
}

func translateOpenAITools(tools []openai.Tool) ([]anthropic.Tool, error) {
	if len(tools) == 0 {
		return nil, nil
	}

	out := make([]anthropic.Tool, 0, len(tools))
	for _, tool := range tools {
		if tool.Type != "function" || tool.Function.Name == "" {
			return nil, errors.New("only named function tools are supported")
		}

		schema := tool.Function.Parameters
		if len(schema) == 0 || string(schema) == "null" {
			schema = json.RawMessage(`{"type":"object"}`)
		}

		out = append(out, anthropic.Tool{
			Name:        tool.Function.Name,
			Description: tool.Function.Description,
			InputSchema: schema,
		})
	}

	return out, nil
}

func translateOpenAIToolChoice(raw json.RawMessage) (*anthropic.ToolChoice, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	var mode string
	if err := json.Unmarshal(raw, &mode); err == nil {
		switch mode {
		case "auto":
			return &anthropic.ToolChoice{Type: "auto"}, nil
		case "required":
			return &anthropic.ToolChoice{Type: "any"}, nil
		case "none":
			return &anthropic.ToolChoice{Type: "none"}, nil
		default:
			return nil, fmt.Errorf("unsupported tool_choice %q", mode)
		}
	}

	var named struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &named); err != nil {
		return nil, fmt.Errorf("decode tool_choice: %w", err)
	}

	if named.Type != "function" || named.Function.Name == "" {
		return nil, errors.New("tool_choice object must specify a function name")
	}

	return &anthropic.ToolChoice{Type: "tool", Name: named.Function.Name}, nil
}

func translateAnthropicErrorToOpenAI(resp *http.Response) {
	body := resp.Body
	defer func() { _ = body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(body, sse.MaxEventBytes))
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	var parsed anthropic.ErrorResponse
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Error.Message == "" {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	converted, err := json.Marshal(openai.ErrorResponse{
		Error: openai.ErrorDetail{
			Message: parsed.Error.Message,
			Type:    cmp.Or(parsed.Error.Type, "api_error"),
		},
	})
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return
	}

	replaceResponseBody(resp, converted)
}

func translateAnthropicJSONToOpenAI(resp *http.Response, requestedModel string) (func() *TokenUsage, error) {
	body := resp.Body
	defer func() { _ = body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(body, maxTranslatedResponseBytes+1))
	if err != nil || len(raw) > maxTranslatedResponseBytes {
		return nil, ErrUpstreamResponse
	}

	var msg anthropic.MessageResponse
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, ErrUpstreamResponse
	}

	var textBuf strings.Builder
	var thinkingBuf strings.Builder
	var toolCalls []openai.ToolCall
	for _, block := range msg.Content {
		switch {
		case block.Text != nil:
			textBuf.WriteString(block.Text.Text)
		case block.Thinking != nil:
			thinkingBuf.WriteString(block.Thinking.Thinking)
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

	var content *string
	if text := textBuf.String(); text != "" || len(toolCalls) == 0 {
		content = &text
	}

	var usage *TokenUsage
	if msg.Usage != nil {
		usage = newTokenUsage(msg.Usage.TotalInputTokens(), msg.Usage.OutputTokens)
	}

	stopReason := ""
	if msg.StopReason != nil {
		stopReason = *msg.StopReason
	}

	out := openai.ChatResponse{
		ID:      cmp.Or(msg.ID, randomID("chatcmpl-")),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   cmp.Or(msg.Model, requestedModel),
		Choices: []openai.ChatChoice{{
			Index: 0,
			Message: openai.ResponseMessage{
				Role:             "assistant",
				Content:          content,
				ReasoningContent: thinkingBuf.String(),
				ToolCalls:        toolCalls,
			},
			FinishReason: mapAnthropicStopReason(stopReason),
		}},
		Usage: buildOpenAIUsage(usage),
	}

	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}

	replaceResponseBody(resp, encoded)

	return func() *TokenUsage { return usage }, nil
}

func mapAnthropicStopReason(reason string) string {
	switch reason {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		return "stop"
	}
}

func buildOpenAIUsage(usage *TokenUsage) *openai.ChatUsage {
	if usage == nil {
		return nil
	}

	var prompt, completion uint64
	if usage.InputTokens != nil {
		prompt = *usage.InputTokens
	}

	if usage.OutputTokens != nil {
		completion = *usage.OutputTokens
	}

	total := prompt + completion

	return &openai.ChatUsage{
		PromptTokens:     &prompt,
		CompletionTokens: &completion,
		TotalTokens:      &total,
	}
}
