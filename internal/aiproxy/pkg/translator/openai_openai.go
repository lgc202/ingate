// Package translator 按客户端与后端的协议组合适配 AI 请求。
// 当前实现 OpenAI Chat Completions 与 Responses 的模型名覆盖，不负责路由、鉴权或 HTTP 传输。
package translator

import (
	"encoding/json"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/endpointspec"
)

// TranslateOpenAIToOpenAI 改写已校验请求的模型名并使用 request.Fields 生成新正文。
// 模型名未变化时返回原始正文，调用方只读。
func TranslateOpenAIToOpenAI(body []byte, request *endpointspec.OpenAIRequest, modelNameOverride string) ([]byte, error) {
	if modelNameOverride == "" || modelNameOverride == request.Model {
		return body, nil
	}

	model, _ := json.Marshal(modelNameOverride)
	request.Fields["model"] = model

	return json.Marshal(request.Fields)
}
