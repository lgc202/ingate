// Package model 实现统一模型代理：
// 入口校验与鉴权选路在 Proxy 流水线中执行，线缆结构体位于 schema/*，协议适配与双向翻译位于 translator。
package model

import (
	"net/http"

	"github.com/lgc202/ingate/internal/dataplane/ai/model/schema/anthropic"
	"github.com/lgc202/ingate/internal/dataplane/ai/model/schema/openai"
	"github.com/lgc202/ingate/internal/dataplane/ai/model/translator"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
)

// ErrorResponse 是 OpenAI 错误响应信封的类型别名，供同进程外层路由复写本地错误。
type ErrorResponse = openai.ErrorResponse

// WriteError 按 OpenAI HTTP 错误格式写回本地产生的公开错误。
func WriteError(w http.ResponseWriter, status int, reason, message string) {
	openai.WriteError(w, status, reason, message)
}

func credentialsForOperation(header http.Header, allowAPIKey bool) snapshot.ConsumerCredentials {
	creds := snapshot.ConsumerCredentials{Authorization: header.Values("Authorization")}
	if allowAPIKey {
		creds.APIKey = header.Values("x-api-key")
	}

	return creds
}

func writeOperationError(w http.ResponseWriter, op translator.Operation, status int, code, message string) {
	if op == translator.OpMessages {
		anthropic.WriteError(w, status, message)
		return
	}

	openai.WriteError(w, status, code, message)
}

func writeMethodNotAllowed(w http.ResponseWriter, op translator.Operation, allow string) {
	w.Header().Set("Allow", allow)
	writeOperationError(
		w,
		op,
		http.StatusMethodNotAllowed,
		"MODEL_METHOD_NOT_ALLOWED",
		"HTTP method is not allowed for this model operation",
	)
}
