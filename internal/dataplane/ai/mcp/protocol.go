// Package mcp 实现 MCP Streamable HTTP（2026-07-28）协议代理，包含信封校验、工具目录聚合、流式转发与访问日志。
// 依据：https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http。
package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version 是首版唯一支持的 MCP 协议版本；声明其他版本或缺失版本头按官方规范拒绝。
const Version = "2026-07-28"

const (
	methodDiscover  = "server/discover"
	methodListTools = "tools/list"
	methodCallTool  = "tools/call"

	codeParseError                 = jsonrpc.CodeParseError
	codeInvalidRequest             = jsonrpc.CodeInvalidRequest
	codeMethodNotFound             = jsonrpc.CodeMethodNotFound
	codeInvalidParams              = jsonrpc.CodeInvalidParams
	codeInternalError              = jsonrpc.CodeInternalError
	codeHeaderMismatch             = mcpsdk.CodeHeaderMismatch
	codeUnsupportedProtocolVersion = mcpsdk.CodeUnsupportedProtocolVersion
	codeRateLimitExceeded          = -32010

	protocolVersionHeader = "MCP-Protocol-Version"
	methodHeader          = "Mcp-Method"
	nameHeader            = "Mcp-Name"
	base64Prefix          = "=?base64?"
	base64Suffix          = "?="
)

type protocolError struct {
	code    int
	message string
	id      json.RawMessage
	data    *versionErrorData
}

type versionErrorData struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

type jsonRPCErrorResponse struct {
	Version string           `json:"jsonrpc"`
	ID      json.RawMessage  `json:"id"`
	Error   jsonRPCErrorBody `json:"error"`
}

type jsonRPCErrorBody struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Data    *versionErrorData `json:"data,omitempty"`
}

// message 表示已解析并通过镜像头校验的 JSON-RPC 请求或通知。
type message struct {
	id        json.RawMessage
	method    string
	name      string
	hasCursor bool
	fields    map[string]json.RawMessage
	params    map[string]json.RawMessage
}

type messageMeta struct {
	bodyVersion string
	nameField   json.RawMessage
	requireName bool
}

func (e *protocolError) Error() string {
	return fmt.Sprintf("MCP protocol error %d: %s", e.code, e.message)
}

func (m message) rewriteToolCall(upstreamName string) ([]byte, error) {
	encoded, _ := json.Marshal(upstreamName)
	m.params["name"] = encoded
	params, err := json.Marshal(m.params)
	if err != nil {
		return nil, err
	}

	m.fields["params"] = params

	return json.Marshal(m.fields)
}

// parseRequest 校验 JSON-RPC 信封和镜像 Header，并返回可信的消息方法与名称。
// 版本头必须存在且为 Version，并与正文 params._meta 的协议版本一致；请求还必须带
// 与 method 一致的 Mcp-Method 和适用方法的 Mcp-Name。通知只校验版本头。
func parseRequest(header http.Header, body []byte) (message, error) {
	// 1. 校验 JSON-RPC 信封并提取协议版本与需要镜像校验的名称字段。
	msg, meta, err := parseMessage(body)
	if err != nil {
		return message{}, err
	}

	// 2. 校验 MCP-Protocol-Version 请求头及正文版本一致性。
	version, err := requireHeader(header, protocolVersionHeader, msg.id)
	if err != nil {
		return message{}, err
	}

	if _, err := time.Parse(time.DateOnly, version); err != nil {
		return message{}, headerMismatch("invalid MCP-Protocol-Version header", msg.id)
	}

	if version != Version {
		return message{}, &protocolError{
			code:    codeUnsupportedProtocolVersion,
			message: "Unsupported protocol version",
			id:      msg.id,
			data:    &versionErrorData{Supported: []string{Version}, Requested: version},
		}
	}

	if len(msg.id) == 0 {
		return msg, nil
	}

	if meta.bodyVersion != version {
		return message{}, headerMismatch("MCP-Protocol-Version header does not match body protocol version", msg.id)
	}

	// 3. 校验 Mcp-Method 与适用方法的 Mcp-Name 镜像头。
	method, err := requireHeader(header, methodHeader, msg.id)
	if err != nil {
		return message{}, err
	}

	if method != msg.method {
		return message{}, headerMismatch("Mcp-Method header does not match body method", msg.id)
	}

	if !meta.requireName {
		return msg, nil
	}

	raw, err := requireHeader(header, nameHeader, msg.id)
	if err != nil {
		return message{}, err
	}

	name, ok := decodeHeaderValue(raw)
	if !ok {
		return message{}, headerMismatch("invalid Mcp-Name header encoding", msg.id)
	}

	var expectedName *string
	if err := json.Unmarshal(meta.nameField, &expectedName); err != nil || expectedName == nil {
		return message{}, headerMismatch("missing or invalid body name", msg.id)
	}

	if name != *expectedName {
		return message{}, headerMismatch("Mcp-Name header does not match body name", msg.id)
	}

	msg.name = name

	return msg, nil
}

func encodeNameHeader(name string) string {
	if name == "" || name != strings.TrimSpace(name) || strings.ContainsFunc(name, invalidHeaderRune) || isEncodedHeaderValue(name) {
		return base64Prefix + base64.StdEncoding.EncodeToString([]byte(name)) + base64Suffix
	}

	return name
}

func writeJSONRPCError(w http.ResponseWriter, status, code int, msg string, id json.RawMessage, data *versionErrorData) {
	body := jsonRPCErrorResponse{
		Version: "2.0",
		ID:      id,
		Error:   jsonRPCErrorBody{Code: code, Message: msg, Data: data},
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func parseMessage(body []byte) (message, messageMeta, error) {
	if !utf8.Valid(body) {
		return message{}, messageMeta{}, &protocolError{code: codeParseError, message: "invalid UTF-8 JSON payload"}
	}

	fields, err := unmarshalStrictObject(body, "invalid JSON-RPC message")
	if err != nil {
		return message{}, messageMeta{}, err
	}

	var method, version string
	if json.Unmarshal(fields["jsonrpc"], &version) != nil || version != "2.0" ||
		json.Unmarshal(fields["method"], &method) != nil || method == "" || fields["result"] != nil || fields["error"] != nil {
		return message{}, messageMeta{}, &protocolError{code: codeInvalidRequest, message: "invalid JSON-RPC request or notification"}
	}

	id := fields["id"]
	if len(id) != 0 && !validMessageID(id) {
		return message{}, messageMeta{}, &protocolError{code: codeInvalidRequest, message: "invalid JSON-RPC request id"}
	}

	msg := message{id: id, method: method}
	var meta messageMeta
	if raw := fields["params"]; len(raw) != 0 {
		if err := parseMessageParams(raw, fields, &msg, &meta); err != nil {
			return message{}, messageMeta{}, err
		}
	}

	switch method {
	case methodCallTool, "prompts/get", "resources/read":
		meta.requireName = true
	}

	return msg, meta, nil
}

func parseMessageParams(
	raw json.RawMessage,
	fields map[string]json.RawMessage,
	msg *message,
	meta *messageMeta,
) error {
	params, err := unmarshalStrictObject(raw, "invalid JSON-RPC params")
	if err != nil {
		return err
	}

	isToolCall := msg.method == methodCallTool && len(msg.id) != 0
	if rawMeta := params["_meta"]; len(rawMeta) != 0 {
		bodyMeta, err := unmarshalStrictObject(rawMeta, "invalid JSON-RPC metadata")
		if err != nil {
			return err
		}

		if rawVersion := bodyMeta[mcpsdk.MetaKeyProtocolVersion]; len(rawVersion) != 0 {
			if err := json.Unmarshal(rawVersion, &meta.bodyVersion); err != nil {
				return &protocolError{code: codeInvalidRequest, message: "invalid JSON-RPC protocol version"}
			}
		}
	}

	if cursor := params["cursor"]; msg.method == methodListTools && len(cursor) != 0 {
		var value string
		msg.hasCursor = json.Unmarshal(cursor, &value) != nil || value != ""
	}

	if isToolCall {
		msg.fields = fields
		msg.params = params
	}

	switch msg.method {
	case methodCallTool, "prompts/get":
		meta.nameField = params["name"]
	case "resources/read":
		meta.nameField = params["uri"]
	}

	return nil
}

func unmarshalStrictObject(data []byte, invalidMessage string) (map[string]json.RawMessage, error) {
	if !json.Valid(data) {
		return nil, &protocolError{code: codeParseError, message: invalidMessage}
	}

	fields, err := decodeStrictJSONObject(data)
	if err != nil {
		return nil, &protocolError{code: codeInvalidRequest, message: invalidMessage}
	}

	return fields, nil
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

func validMessageID(id json.RawMessage) bool {
	if id[0] == '"' {
		return true
	}

	number := strings.TrimPrefix(string(id), "-")

	return number != "" && !strings.ContainsFunc(number, func(r rune) bool { return r < '0' || r > '9' })
}

func requireHeader(header http.Header, name string, id json.RawMessage) (string, error) {
	values := header.Values(name)
	if len(values) == 0 {
		return "", headerMismatch("missing "+name+" header", id)
	}

	if len(values) != 1 {
		return "", headerMismatch("invalid "+name+" header", id)
	}

	value := values[0]
	if value == "" || value != strings.TrimSpace(value) || strings.ContainsFunc(value, invalidHeaderRune) {
		return "", headerMismatch("invalid "+name+" header", id)
	}

	return value, nil
}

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

func headerMismatch(msg string, id json.RawMessage) *protocolError {
	return &protocolError{code: codeHeaderMismatch, message: msg, id: id}
}
