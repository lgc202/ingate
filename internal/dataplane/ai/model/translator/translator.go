// Package translator 实现模型入口与上游协议之间的透传适配与双向翻译，
// 只依赖 schema/* 与 sse，不耦合 xDS、Envoy、限流或访问日志运行时。
package translator

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const maxTranslatedResponseBytes = 16 << 20

var (
	// ErrInvalidRequest 表示客户端请求体不满足当前协议或翻译前置约束，应返回 400。
	ErrInvalidRequest = errors.New("invalid model request")
	// ErrUpstreamResponse 表示上游响应超出翻译上限或无法解码为目标协议，应返回 502。
	ErrUpstreamResponse = errors.New("invalid upstream model response")
)

// Operation 表示模型代理对外暴露的推理入口操作类型。
type Operation uint8

const (
	// OpChatCompletions 对应 POST /v1/chat/completions。
	OpChatCompletions Operation = iota
	// OpResponses 对应 POST /v1/responses。
	OpResponses
	// OpMessages 对应 POST /v1/messages。
	OpMessages
)

// TokenUsage 保存单次推理响应提取出的输入与输出 Token 计数。
type TokenUsage struct {
	InputTokens  *uint64
	OutputTokens *uint64
}

// RequestEnvelope 保存已通过基础安全边界校验的顶层 JSON 字段与请求模型名。
type RequestEnvelope struct {
	Model   string
	Fields  map[string]json.RawMessage
	RawBody []byte
}

// RequestParams 封装准备出站请求所需的输入上下文。
type RequestParams struct {
	Envelope          *RequestEnvelope
	ClientHeaders     http.Header
	UpstreamModel     string
	ModelOverride     string
	EnsureStreamUsage bool
}

// OutboundSpec 描述适配或翻译后的出站路径、正文、允许头及响应阶段状态。
type OutboundSpec struct {
	Path    string
	Body    []byte
	Accept  []string
	Headers http.Header
	State   any
}

// ResponseParams 封装响应包装或翻译阶段所需的输入上下文。
type ResponseParams struct {
	RequestedModel string
	State          any
	TrackUsage     bool
}

// Translator 抽象单对 (入口操作, 上游协议) 的出站请求适配与响应包装。
type Translator interface {
	PrepareRequest(params RequestParams) (OutboundSpec, error)
	WrapResponse(resp *http.Response, params ResponseParams) (func() *TokenUsage, error)
}

// Lookup 根据入口操作与上游协议格式返回对应的适配器或跨协议翻译器。
func Lookup(op Operation, provider gateway.AIProvider) (Translator, bool) {
	switch provider {
	case gateway.AIProviderOpenAI:
		switch op {
		case OpChatCompletions, OpResponses:
			return openAIPassthrough{op: op}, true
		case OpMessages:
			return messagesToOpenAI{}, true
		}
	case gateway.AIProviderAnthropic:
		switch op {
		case OpMessages:
			return anthropicPassthrough{}, true
		case OpChatCompletions:
			return chatToAnthropic{}, true
		}
	}

	return nil, false
}

// ParseRequest 校验入口请求的 UTF-8、无重复顶层键、非空 model 以及 Responses 的非后台约束。
func ParseRequest(op Operation, body []byte) (*RequestEnvelope, error) {
	if !utf8.Valid(body) {
		return nil, fmt.Errorf("%w: model request must be valid UTF-8", ErrInvalidRequest)
	}

	fields, err := decodeStrictJSONObject(body)
	if err != nil {
		return nil, fmt.Errorf("%w: decode model request: %w", ErrInvalidRequest, err)
	}

	if fields == nil {
		return nil, fmt.Errorf("%w: model request must be a JSON object", ErrInvalidRequest)
	}

	rawModel, exists := fields["model"]
	if !exists {
		return nil, fmt.Errorf("%w: model is required", ErrInvalidRequest)
	}

	var modelName string
	if err := json.Unmarshal(rawModel, &modelName); err != nil {
		return nil, fmt.Errorf("%w: decode model: %w", ErrInvalidRequest, err)
	}

	if modelName == "" {
		return nil, fmt.Errorf("%w: model must be a nonempty string", ErrInvalidRequest)
	}

	if op == OpResponses {
		if background, exists := fields["background"]; exists {
			var enabled bool
			if err := json.Unmarshal(background, &enabled); err != nil {
				return nil, fmt.Errorf("%w: decode response background: %w", ErrInvalidRequest, err)
			}

			if enabled {
				return nil, fmt.Errorf("%w: background responses are not supported", ErrInvalidRequest)
			}
		}
	}

	return &RequestEnvelope{Model: modelName, Fields: fields, RawBody: body}, nil
}

// PublicPath 返回入口操作对应的对外 HTTP 路径。
func (op Operation) PublicPath() string {
	switch op {
	case OpResponses:
		return gateway.ModelResponsesPath
	case OpMessages:
		return gateway.ModelMessagesPath
	default:
		return gateway.ModelChatCompletionsPath
	}
}

// Total 返回输入与输出 Token 之和，用于配额结算。
func (u *TokenUsage) Total() int64 {
	var total uint64
	if u.InputTokens != nil {
		total += *u.InputTokens
	}

	if u.OutputTokens != nil {
		total += *u.OutputTokens
	}

	return int64(total)
}

func newTokenUsage(inputTokens, outputTokens *uint64) *TokenUsage {
	if inputTokens == nil && outputTokens == nil {
		return nil
	}

	return &TokenUsage{InputTokens: inputTokens, OutputTokens: outputTokens}
}

func mergeUsage(dst, src *TokenUsage) *TokenUsage {
	if src == nil {
		return dst
	}

	if dst == nil {
		return src
	}

	if src.InputTokens != nil {
		dst.InputTokens = src.InputTokens
	}

	if src.OutputTokens != nil {
		dst.OutputTokens = src.OutputTokens
	}

	return dst
}

func isStreamEnabled(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}

	var enabled bool

	return json.Unmarshal(raw, &enabled) == nil && enabled
}

func replaceResponseBody(resp *http.Response, payload []byte) {
	resp.Body = io.NopCloser(bytes.NewReader(payload))
	resp.ContentLength = int64(len(payload))
	resp.Header.Set("Content-Type", "application/json")
	resp.Header.Set("Content-Length", strconv.Itoa(len(payload)))
}

func randomID(prefix string) string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])

	return prefix + hex.EncodeToString(raw[:])
}

func decodeStrictJSONObject(data []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}

	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected JSON object")
	}

	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}

		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("expected string key")
		}

		if _, dup := fields[key]; dup {
			return nil, fmt.Errorf("duplicate field %q", key)
		}

		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}

		fields[key] = raw
	}

	if _, err := dec.Token(); err != nil {
		return nil, err
	}

	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("unexpected trailing JSON data")
	}

	return fields, nil
}
