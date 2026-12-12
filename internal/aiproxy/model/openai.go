// Package model 实现 OpenAI 兼容的模型代理，包含协议校验、模型改写、用量提取、出站转发与访问日志。
package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	sigsjson "sigs.k8s.io/json"
)

// ErrorResponse 表达响应开始前本地产生的 OpenAI HTTP 错误，不是流式错误事件。
type ErrorResponse struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

type request struct {
	model  string
	fields map[string]json.RawMessage
}

type modelList struct {
	Object string      `json:"object"`
	Data   []modelItem `json:"data"`
}

type modelItem struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// WriteError 按 OpenAI HTTP 错误格式写回本地产生的公开错误。
// 仅编码安全的公开状态码、原因码和消息，不读取内部错误原因。
func WriteError(w http.ResponseWriter, status int, reason, message string) {
	kind := "server_error"
	if status < http.StatusInternalServerError {
		kind = "invalid_request_error"
	}

	response := ErrorResponse{Error: errorDetail{
		Message: message,
		Type:    kind,
		Code:    new(reason),
	}}
	w.Header().Set("Content-Type", "application/json")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	w.WriteHeader(status)
	// 此处仅含可编码字符串字段；响应头已写出，失败后不能再写第二份错误体。
	_ = json.NewEncoder(w).Encode(response)
}

// parseResponses 校验创建操作的 JSON、原始模型名和非后台运行限制。
// 与 Chat Completions 共用 model 边界；background 为 true 时拒绝，不静默改写。
func parseResponses(body []byte) (*request, error) {
	req, err := parseRequest(body)
	if err != nil {
		return nil, err
	}

	if background, exists := req.fields["background"]; exists {
		var enabled bool
		if err := json.Unmarshal(background, &enabled); err != nil {
			return nil, fmt.Errorf("decode response background: %w", err)
		}

		if enabled {
			return nil, errors.New("background responses are not supported")
		}
	}

	return req, nil
}

// rewriteModel 改写已校验请求的模型名并使用 req.fields 生成新正文。
// 模型名未变化时返回原始正文，调用方只读。
func rewriteModel(body []byte, req *request, modelNameOverride string) ([]byte, error) {
	if modelNameOverride == "" || modelNameOverride == req.model {
		return body, nil
	}

	encoded, _ := json.Marshal(modelNameOverride)
	req.fields["model"] = encoded

	return json.Marshal(req.fields)
}

// parseRequest 保留未知字段，仅统一两个创建操作的 JSON 对象与 model 边界。
func parseRequest(body []byte) (*request, error) {
	if !utf8.Valid(body) {
		return nil, errors.New("model request must be valid UTF-8")
	}

	var fields map[string]json.RawMessage
	strictErrors, err := sigsjson.UnmarshalStrict(body, &fields, sigsjson.DisallowDuplicateFields)
	if err != nil {
		return nil, fmt.Errorf("decode model request: %w", err)
	}

	if len(strictErrors) != 0 {
		return nil, fmt.Errorf("decode model request fields: %w", errors.Join(strictErrors...))
	}

	if fields == nil {
		return nil, errors.New("model request must be a JSON object")
	}

	rawModel, exists := fields["model"]
	if !exists {
		return nil, errors.New("model request model is required")
	}

	var modelName string
	if err := json.Unmarshal(rawModel, &modelName); err != nil {
		return nil, fmt.Errorf("decode request model: %w", err)
	}

	if modelName == "" {
		return nil, errors.New("request model must be a nonempty string")
	}

	return &request{model: modelName, fields: fields}, nil
}
