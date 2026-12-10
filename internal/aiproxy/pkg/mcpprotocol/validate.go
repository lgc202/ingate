// Package mcpprotocol 校验 MCP Streamable HTTP（2026-07-28）请求信封和镜像 Header，
// 并负责改写 tools/call 的工具名和编码本地 JSON-RPC 响应。
// 依据：https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http。
package mcpprotocol

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version 是首版唯一支持的 MCP 协议版本；声明其他版本或缺失版本头按官方规范拒绝。
const Version = "2026-07-28"

// 工具访问权限使用的 MCP 方法名。
const (
	// MethodDiscover 表示服务发现请求，按授权裁剪服务能力声明。
	MethodDiscover = "server/discover"
	// MethodListTools 表示工具目录查询请求，按授权过滤返回的工具条目。
	MethodListTools = "tools/list"
	// MethodCallTool 表示工具调用请求，转发前校验目标工具名权限。
	MethodCallTool = "tools/call"
)

// 官方规范定义的 JSON-RPC 与 MCP 错误码。
const (
	// CodeParseError 表示正文不是合法 JSON。
	CodeParseError = jsonrpc.CodeParseError
	// CodeInvalidRequest 表示正文不是合法的 JSON-RPC 请求或通知。
	CodeInvalidRequest = jsonrpc.CodeInvalidRequest
	// CodeMethodNotFound 表示路由不支持该 JSON-RPC 方法。
	CodeMethodNotFound = jsonrpc.CodeMethodNotFound
	// CodeInvalidParams 表示请求参数不适用于该路由。
	CodeInvalidParams = jsonrpc.CodeInvalidParams
	// CodeInternalError 表示网关无法完成请求，不公开内部失败原因。
	CodeInternalError = jsonrpc.CodeInternalError
	// CodeHeaderMismatch 表示镜像 Header 缺失、畸形或与正文不一致。
	CodeHeaderMismatch = mcpsdk.CodeHeaderMismatch
	// CodeUnsupportedProtocolVersion 表示请求声明的协议版本不在支持范围。
	CodeUnsupportedProtocolVersion = mcpsdk.CodeUnsupportedProtocolVersion
)

const (
	protocolVersionHeader = "MCP-Protocol-Version"
	methodHeader          = "Mcp-Method"
	nameHeader            = "Mcp-Name"
	base64Prefix          = "=?base64?"
	base64Suffix          = "?="
)

// Error 是一次网关校验产生的 JSON-RPC 错误内容，不携带内部实现细节。
// ID 是请求 id 的原样副本；通知或无法解析时为空，写出为 null。
type Error struct {
	Code    int
	Message string
	ID      json.RawMessage
	// Data 是错误附加数据，例如版本拒绝的 supported/requested。
	Data *VersionErrorData
}

// VersionErrorData describes the supported and requested protocol versions.
type VersionErrorData struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

// parsedMessage 是一次已解析的 JSON-RPC 信封，只保留校验所需字段。
type parsedMessage struct {
	id          json.RawMessage
	method      string
	isRequest   bool
	bodyVersion string
	paramsName  json.RawMessage
	paramsURI   json.RawMessage
	hasCursor   bool
	fields      map[string]json.RawMessage
	params      map[string]json.RawMessage
}

// Message 保留已经通过请求与 Header 一致性校验的字段。
type Message struct {
	Method    string
	Name      string
	ID        json.RawMessage
	HasCursor bool
	fields    map[string]json.RawMessage
	params    map[string]json.RawMessage
}

// Error 只公开可安全返回的消息，不暴露内部原因。
func (e *Error) Error() string {
	return fmt.Sprintf("MCP protocol error %d: %s", e.Code, e.Message)
}

// EncodeNameHeader 按 MCP 镜像头规则编码工具名，包含字面 Base64 标记转义。
func EncodeNameHeader(name string) string {
	if name == "" || name != strings.TrimSpace(name) || strings.ContainsFunc(name, invalidHeaderRune) || isEncodedHeaderValue(name) {
		return base64Prefix + base64.StdEncoding.EncodeToString([]byte(name)) + base64Suffix
	}

	return name
}

// WriteError 按 JSON-RPC 2.0 写回一条错误响应，并设置给定的 HTTP 状态。
func WriteError(w http.ResponseWriter, status, code int, message string, id json.RawMessage, data *VersionErrorData) {
	type errorDetail struct {
		Code    int               `json:"code"`
		Message string            `json:"message"`
		Data    *VersionErrorData `json:"data,omitempty"`
	}

	body := struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   errorDetail     `json:"error"`
	}{Version: "2.0", ID: id, Error: errorDetail{Code: code, Message: message, Data: data}}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// 写出失败时响应已开始，不能再追加业务错误；编码本身只包含可编码字段。
	_ = json.NewEncoder(w).Encode(body)
}

// ParseMessage 校验 JSON-RPC 信封和镜像 Header，并返回可信的消息方法与名称。
// 版本头必须存在且为 Version，并与正文 params._meta 的协议版本一致；请求还必须带
// 与 method 一致的 Mcp-Method 和适用方法的 Mcp-Name。通知的 Header 要求本修订未定义，
// 只校验版本头。返回 *Error 时调用方按 JSON-RPC 错误写回。
func ParseMessage(header http.Header, body []byte) (Message, error) {
	parsed, err := parseMessage(body)
	if err != nil {
		return Message{}, err
	}

	version, err := singleHeader(header, protocolVersionHeader)
	if err != nil {
		return Message{}, headerMismatch("invalid MCP-Protocol-Version header", parsed.id)
	}

	if version == "" {
		return Message{}, headerMismatch("missing MCP-Protocol-Version header", parsed.id)
	}

	if _, err := time.Parse(time.DateOnly, version); err != nil {
		return Message{}, headerMismatch("invalid MCP-Protocol-Version header", parsed.id)
	}

	if version != Version {
		return Message{}, &Error{
			Code:    CodeUnsupportedProtocolVersion,
			Message: "Unsupported protocol version",
			ID:      parsed.id,
			Data:    &VersionErrorData{Supported: []string{Version}, Requested: version},
		}
	}

	if parsed.isRequest && parsed.bodyVersion != version {
		return Message{}, headerMismatch("MCP-Protocol-Version header does not match body protocol version", parsed.id)
	}

	message := Message{Method: parsed.method, ID: parsed.id, HasCursor: parsed.hasCursor, fields: parsed.fields, params: parsed.params}
	if !parsed.isRequest {
		return message, nil
	}

	method, err := singleHeader(header, methodHeader)
	if err != nil {
		return Message{}, headerMismatch("invalid Mcp-Method header", parsed.id)
	}

	if method == "" {
		return Message{}, headerMismatch("missing Mcp-Method header", parsed.id)
	}

	if method != parsed.method {
		return Message{}, headerMismatch("Mcp-Method header does not match body method", parsed.id)
	}

	expectedField, required := messageName(parsed)
	if !required {
		return message, nil
	}

	raw, err := singleHeader(header, nameHeader)
	if err != nil {
		return Message{}, headerMismatch("invalid Mcp-Name header", parsed.id)
	}

	if raw == "" {
		return Message{}, headerMismatch("missing Mcp-Name header", parsed.id)
	}

	name, ok := decodeHeaderValue(raw)
	if !ok {
		return Message{}, headerMismatch("invalid Mcp-Name header encoding", parsed.id)
	}

	var expectedName *string
	if err := json.Unmarshal(expectedField, &expectedName); err != nil || expectedName == nil {
		return Message{}, headerMismatch("missing or invalid body name", parsed.id)
	}

	if name != *expectedName {
		return Message{}, headerMismatch("Mcp-Name header does not match body name", parsed.id)
	}

	message.Name = name

	return message, nil
}

// parseMessage 解码并检查 JSON-RPC 信封。转发时重新编码信封、参数和校验过的元数据。
// 未知业务字段仍由后端解释；id 保留原始字节，不经过浮点转换。
func parseMessage(body []byte) (parsedMessage, error) {
	// RawMessage 保留参数和扩展字段的字节，重新编码信封不会修复其中的非法 UTF-8。
	if !utf8.Valid(body) {
		return parsedMessage{}, &Error{Code: CodeParseError, Message: "invalid UTF-8 JSON payload"}
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		code := CodeInvalidRequest
		if _, ok := errors.AsType[*json.SyntaxError](err); ok {
			code = CodeParseError
		}

		return parsedMessage{}, &Error{Code: code, Message: "invalid JSON-RPC message"}
	}

	var method, version string
	if json.Unmarshal(fields["jsonrpc"], &version) != nil || version != "2.0" ||
		json.Unmarshal(fields["method"], &method) != nil || method == "" || fields["result"] != nil || fields["error"] != nil {
		return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC request or notification"}
	}

	id := fields["id"]
	if len(id) != 0 && !validMessageID(id) {
		return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC request id"}
	}

	parsed := parsedMessage{id: id, method: method, isRequest: len(id) != 0}
	if raw := fields["params"]; len(raw) != 0 {
		var params map[string]json.RawMessage
		if err := json.Unmarshal(raw, &params); err != nil {
			return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC params"}
		}

		parsed.paramsName = params["name"]
		parsed.paramsURI = params["uri"]
		if rawMeta := params["_meta"]; len(rawMeta) != 0 {
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(rawMeta, &meta); err != nil {
				return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC metadata"}
			}

			if rawVersion := meta[mcpsdk.MetaKeyProtocolVersion]; len(rawVersion) != 0 {
				if err := json.Unmarshal(rawVersion, &parsed.bodyVersion); err != nil {
					return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC protocol version"}
				}
			}

			if method == MethodCallTool && parsed.isRequest {
				canonicalMeta, err := json.Marshal(meta)
				if err != nil {
					return parsedMessage{}, &Error{Code: CodeInvalidRequest, Message: "invalid JSON-RPC metadata"}
				}

				params["_meta"] = canonicalMeta
			}
		}

		if cursor := params["cursor"]; method == MethodListTools && len(cursor) != 0 {
			var value string
			// The aggregated route rejects nonempty cursors and values of the wrong type.
			parsed.hasCursor = json.Unmarshal(cursor, &value) != nil || value != ""
		}

		if method == MethodCallTool && parsed.isRequest {
			parsed.fields = fields
			parsed.params = params
		}
	}

	return parsed, nil
}

// validMessageID 检查已解码的 JSON 值是否为 MCP 允许的字符串或整数。
func validMessageID(id json.RawMessage) bool {
	if id[0] == '"' {
		return true
	}

	number := strings.TrimPrefix(string(id), "-")

	return number != "" && !strings.ContainsFunc(number, func(r rune) bool { return r < '0' || r > '9' })
}

// messageName 返回适用方法要求与 Mcp-Name 一致的正文值；其他方法不要求该 Header。
func messageName(parsed parsedMessage) (json.RawMessage, bool) {
	switch parsed.method {
	case MethodCallTool, "prompts/get":
		return parsed.paramsName, true
	case "resources/read":
		return parsed.paramsURI, true
	default:
		return nil, false
	}
}

// singleHeader 读取单个 Header 值；缺失返回空字符串，重复或空白值返回错误。
func singleHeader(header http.Header, name string) (string, error) {
	values := header.Values(name)
	if len(values) == 0 {
		return "", nil
	}

	if len(values) != 1 {
		return "", errors.New("duplicate header")
	}

	value := values[0]
	if value == "" || value != strings.TrimSpace(value) {
		return "", errors.New("empty header")
	}

	if strings.ContainsFunc(value, invalidHeaderRune) {
		return "", errors.New("invalid header characters")
	}

	return value, nil
}

// decodeHeaderValue 解码 Base64 sentinel；普通值原样返回，非法编码返回 false。
func decodeHeaderValue(value string) (string, bool) {
	if !isEncodedHeaderValue(value) {
		return value, true
	}

	encoded, ok := strings.CutSuffix(strings.TrimPrefix(value, base64Prefix), base64Suffix)
	if !ok {
		return "", false
	}

	decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || !utf8.Valid(decoded) {
		return "", false
	}

	return string(decoded), true
}

func invalidHeaderRune(r rune) bool {
	return r != '\t' && (r < 0x20 || r > 0x7e)
}

func isEncodedHeaderValue(value string) bool {
	return strings.HasPrefix(value, base64Prefix) && strings.HasSuffix(value, base64Suffix)
}

func headerMismatch(message string, id json.RawMessage) *Error {
	return &Error{Code: CodeHeaderMismatch, Message: message, ID: id}
}
