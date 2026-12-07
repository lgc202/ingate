package server

import (
	"encoding/json"
	"errors"
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"

	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/apischema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
)

// encodeModelError 只编码入口和 Handler 已映射的公开错误，不读取 cause 或 metadata。
// 上游响应不经过此编码器；流写出失败也不能在已开始的响应后追加 JSON。
func encodeModelError(w http.ResponseWriter, r *http.Request, err error) {
	public, ok := errors.AsType[*kratoserrors.Error](err)
	if !ok {
		public = errno.ErrInternal
	}

	if record := handler.ModelRequestLogFromContext(r.Context()); record != nil {
		record.StatusCode = int(public.Code)
		record.Reason = public.Reason
	}

	kind := "server_error"
	if public.Code < http.StatusInternalServerError {
		kind = "invalid_request_error"
	}

	response := openai.ErrorResponse{Error: openai.ErrorDetail{
		Message: public.Message,
		Type:    kind,
		Code:    new(public.Reason),
	}}
	w.Header().Set("Content-Type", "application/json")
	if public.Code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	w.WriteHeader(int(public.Code))
	// ErrorEncoder 没有错误返回值；写出失败后不能再写第二份错误响应。
	// 此处仅含可编码的字符串字段，Encode 的失败来自响应写出，不重试或重复记录业务错误。
	_ = json.NewEncoder(w).Encode(response)
}

// encodeMCPError 只编码 MCP 入口适配阶段的公开错误为 JSON-RPC 2.0，不读取 cause 或 metadata。
// 协议信封校验错误由 mcpprotocol 在其职责边界直接写出，不经过此编码器。
func encodeMCPError(w http.ResponseWriter, r *http.Request, err error) {
	public, ok := errors.AsType[*kratoserrors.Error](err)
	if !ok {
		public = errno.ErrInternal
	}

	if record := handler.MCPRequestLogFromContext(r.Context()); record != nil {
		record.StatusCode = int(public.Code)
		record.Reason = public.Reason
	}

	status := int(public.Code)
	code := mcpprotocol.CodeInvalidRequest
	if status >= http.StatusInternalServerError {
		code = mcpprotocol.CodeInternalError
	}

	mcpprotocol.WriteError(w, status, code, public.Message, nil, nil)
}
