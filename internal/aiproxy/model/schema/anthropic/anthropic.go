// Package anthropic 定义 Anthropic Messages API 的强类型线缆结构体、内容块联合体与错误信封。
package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const (
	// DefaultVersion 是客户端未显式指定 anthropic-version 时的默认 API 版本。
	DefaultVersion = "2023-06-01"
	// DefaultMaxTokens 是跨协议请求未提供 max_tokens 时补齐的默认上限。
	DefaultMaxTokens = 4096
)

// ErrorResponse 表示 Anthropic Messages API 的错误响应信封。
type ErrorResponse struct {
	Type  string     `json:"type"`
	Error ErrorEntry `json:"error"`
}

// ErrorEntry 表示 Anthropic 错误类型与说明。
type ErrorEntry struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// Usage 表示 Anthropic Messages API 的用量对象（含提示词缓存 Token）。
type Usage struct {
	InputTokens              *uint64 `json:"input_tokens,omitempty"`
	CacheCreationInputTokens *uint64 `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     *uint64 `json:"cache_read_input_tokens,omitempty"`
	OutputTokens             *uint64 `json:"output_tokens,omitempty"`
}

// SystemPrompt 兼容 Anthropic system 字段的字符串或文本块数组两种格式。
type SystemPrompt []TextBlock

// MessageContent 兼容 Anthropic message.content 字段的字符串或内容块数组两种格式。
type MessageContent []ContentBlock

// ToolResultContent 兼容 tool_result.content 字段的字符串或文本块数组两种格式。
type ToolResultContent string

// MessageRequest 表示 POST /v1/messages 请求体。
type MessageRequest struct {
	Model         string       `json:"model"`
	MaxTokens     int          `json:"max_tokens"`
	System        SystemPrompt `json:"system,omitempty"`
	Messages      []Message    `json:"messages"`
	Temperature   *float64     `json:"temperature,omitempty"`
	TopP          *float64     `json:"top_p,omitempty"`
	StopSequences []string     `json:"stop_sequences,omitempty"`
	Stream        bool         `json:"stream,omitempty"`
	Tools         []Tool       `json:"tools,omitempty"`
	ToolChoice    *ToolChoice  `json:"tool_choice,omitempty"`
}

// Message 表示 Anthropic 对话轮次。
type Message struct {
	Role    string         `json:"role"`
	Content MessageContent `json:"content"`
}

// ContentBlock 是 Anthropic 内容块的强类型联合体，避免拍平结构体的 omitempty 语义歧义。
type ContentBlock struct {
	Text       *TextBlock
	Thinking   *ThinkingBlock
	Image      *ImageBlock
	ToolUse    *ToolUseBlock
	ToolResult *ToolResultBlock
	Raw        json.RawMessage
}

// TextBlock 表示文本内容块；不加 omitempty，确保空字符串也能按协议保留 text 字段。
type TextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ThinkingBlock 表示扩展思考内容块。
type ThinkingBlock struct {
	Type     string `json:"type"`
	Thinking string `json:"thinking"`
}

// ImageBlock 表示图片内容块。
type ImageBlock struct {
	Type   string      `json:"type"`
	Source ImageSource `json:"source"`
}

// ImageSource 表示 base64 或 URL 形式的图片来源。
type ImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

// ToolUseBlock 表示助手发起的工具调用块。
type ToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// ToolResultBlock 表示用户回传的工具执行结果块。
type ToolResultBlock struct {
	Type      string            `json:"type"`
	ToolUseID string            `json:"tool_use_id"`
	Content   ToolResultContent `json:"content"`
}

// Tool 表示 Anthropic 工具声明。
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// ToolChoice 表示 Anthropic 工具选择策略。
type ToolChoice struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
}

// MessageResponse 表示非流式 POST /v1/messages 响应。
type MessageResponse struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Role         string         `json:"role"`
	Model        string         `json:"model"`
	Content      []ContentBlock `json:"content"`
	StopReason   *string        `json:"stop_reason"`
	StopSequence *string        `json:"stop_sequence"`
	Usage        *Usage         `json:"usage,omitempty"`
}

// StreamEvent 表示 Anthropic SSE 事件的通用解码结构。
type StreamEvent struct {
	Type         string            `json:"type"`
	Index        int               `json:"index"`
	Message      *MessageResponse  `json:"message,omitempty"`
	ContentBlock *StreamStartBlock `json:"content_block,omitempty"`
	Delta        *StreamDelta      `json:"delta,omitempty"`
	Usage        *Usage            `json:"usage,omitempty"`
}

// StreamStartBlock 表示 content_block_start 中的块元信息。
type StreamStartBlock struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text,omitempty"`
	Thinking *string         `json:"thinking,omitempty"`
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name,omitempty"`
	Input    json.RawMessage `json:"input,omitempty"`
}

// StreamDelta 表示 content_block_delta 与 message_delta 中的增量载荷。
type StreamDelta struct {
	Type         string  `json:"type,omitempty"`
	Text         string  `json:"text,omitempty"`
	Thinking     string  `json:"thinking,omitempty"`
	PartialJSON  string  `json:"partial_json,omitempty"`
	StopReason   *string `json:"stop_reason,omitempty"`
	StopSequence *string `json:"stop_sequence,omitempty"`
}

// ErrorTypeForStatus 将 HTTP 状态码映射为标准 Anthropic 错误类型。
func ErrorTypeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusMethodNotAllowed,
		http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable:
		return "overloaded_error"
	default:
		return "api_error"
	}
}

// WriteError 按 Anthropic Messages API 错误格式写回本地产生的公开错误。
func WriteError(w http.ResponseWriter, status int, message string) {
	response := ErrorResponse{
		Type:  "error",
		Error: ErrorEntry{Type: ErrorTypeForStatus(status), Message: message},
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}

// NewTextBlock 构造强类型文本内容块。
func NewTextBlock(text string) ContentBlock {
	return ContentBlock{Text: &TextBlock{Type: "text", Text: text}}
}

// NewThinkingBlock 构造强类型思考内容块。
func NewThinkingBlock(thinking string) ContentBlock {
	return ContentBlock{Thinking: &ThinkingBlock{Type: "thinking", Thinking: thinking}}
}

// NewImageBlock 构造强类型图片内容块。
func NewImageBlock(source ImageSource) ContentBlock {
	return ContentBlock{Image: &ImageBlock{Type: "image", Source: source}}
}

// NewToolUseBlock 构造强类型工具调用内容块。
func NewToolUseBlock(id, name string, input json.RawMessage) ContentBlock {
	return ContentBlock{ToolUse: &ToolUseBlock{Type: "tool_use", ID: id, Name: name, Input: input}}
}

// NewToolResultBlock 构造强类型工具结果内容块。
func NewToolResultBlock(toolUseID, content string) ContentBlock {
	return ContentBlock{ToolResult: &ToolResultBlock{
		Type:      "tool_result",
		ToolUseID: toolUseID,
		Content:   ToolResultContent(content),
	}}
}

// TotalInputTokens 汇总普通输入与缓存创建/命中输入 Token。
func (u *Usage) TotalInputTokens() *uint64 {
	if u == nil {
		return nil
	}

	if u.InputTokens == nil && u.CacheCreationInputTokens == nil && u.CacheReadInputTokens == nil {
		return nil
	}

	var total uint64
	if u.InputTokens != nil {
		total += *u.InputTokens
	}

	if u.CacheCreationInputTokens != nil {
		total += *u.CacheCreationInputTokens
	}

	if u.CacheReadInputTokens != nil {
		total += *u.CacheReadInputTokens
	}

	return &total
}

// UnmarshalJSON 解析字符串或文本块数组形式的 system 字段。
func (s *SystemPrompt) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*s = nil
		return nil
	}

	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		if text == "" {
			*s = nil
		} else {
			*s = SystemPrompt{{Type: "text", Text: text}}
		}

		return nil
	}

	var blocks []TextBlock
	if err := json.Unmarshal(data, &blocks); err != nil {
		return fmt.Errorf("decode anthropic system prompt: %w", err)
	}

	*s = SystemPrompt(blocks)

	return nil
}

// Text 拼接全部 system 文本块内容。
func (s SystemPrompt) Text() string {
	var parts []string
	for _, block := range s {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}

	return strings.Join(parts, "\n\n")
}

// UnmarshalJSON 解析字符串或内容块数组形式的 message.content 字段。
func (c *MessageContent) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*c = nil
		return nil
	}

	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*c = MessageContent{NewTextBlock(text)}
		return nil
	}

	var blocks []ContentBlock
	if err := json.Unmarshal(data, &blocks); err != nil {
		return fmt.Errorf("decode anthropic message content: %w", err)
	}

	*c = MessageContent(blocks)

	return nil
}

// UnmarshalJSON 解析字符串或文本块数组形式的 tool_result.content 字段。
func (c *ToolResultContent) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*c = ""
		return nil
	}

	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*c = ToolResultContent(text)
		return nil
	}

	var blocks []TextBlock
	if err := json.Unmarshal(data, &blocks); err != nil {
		return fmt.Errorf("decode anthropic tool_result content: %w", err)
	}

	var buf strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			buf.WriteString(block.Text)
		}
	}

	*c = ToolResultContent(buf.String())

	return nil
}

// MarshalJSON 将强类型内容块编码为对应的 Anthropic JSON 对象。
func (b ContentBlock) MarshalJSON() ([]byte, error) {
	switch {
	case b.Text != nil:
		return json.Marshal(b.Text)
	case b.Thinking != nil:
		return json.Marshal(b.Thinking)
	case b.Image != nil:
		return json.Marshal(b.Image)
	case b.ToolUse != nil:
		return json.Marshal(b.ToolUse)
	case b.ToolResult != nil:
		return json.Marshal(b.ToolResult)
	case len(b.Raw) > 0:
		return b.Raw, nil
	default:
		return nil, errors.New("empty anthropic content block")
	}
}

// UnmarshalJSON 按 type 字段解码为对应的强类型内容块，未知块原样保留在 Raw 中。
func (b *ContentBlock) UnmarshalJSON(data []byte) error {
	var header struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return fmt.Errorf("decode anthropic content block type: %w", err)
	}

	switch header.Type {
	case "text":
		var block TextBlock
		if err := json.Unmarshal(data, &block); err != nil {
			return err
		}

		b.Text = &block
	case "thinking":
		var block ThinkingBlock
		if err := json.Unmarshal(data, &block); err != nil {
			return err
		}

		b.Thinking = &block
	case "image":
		var block ImageBlock
		if err := json.Unmarshal(data, &block); err != nil {
			return err
		}

		b.Image = &block
	case "tool_use":
		var block ToolUseBlock
		if err := json.Unmarshal(data, &block); err != nil {
			return err
		}

		b.ToolUse = &block
	case "tool_result":
		var block ToolResultBlock
		if err := json.Unmarshal(data, &block); err != nil {
			return err
		}

		b.ToolResult = &block
	default:
		b.Raw = append(json.RawMessage(nil), data...)
	}

	return nil
}
