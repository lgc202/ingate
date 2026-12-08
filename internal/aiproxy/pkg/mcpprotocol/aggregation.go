package mcpprotocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	strictjson "sigs.k8s.io/json"
)

const maxCatalogBytes = 1 << 20

// RewriteToolCallRequest 替换已校验 tools/call 的 params.name，保留其余 JSON 字段。
func RewriteToolCallRequest(body []byte, upstreamToolName string) ([]byte, error) {
	message, err := catalogObject(body)
	if err != nil {
		return nil, fmt.Errorf("decode MCP tool call: %w", err)
	}

	params, err := catalogObject(message["params"])
	if err != nil {
		return nil, fmt.Errorf("decode MCP tool call params: %w", err)
	}

	name, err := json.Marshal(upstreamToolName)
	if err != nil {
		return nil, err
	}

	params["name"] = name
	message["params"], err = json.Marshal(params)
	if err != nil {
		return nil, err
	}

	return json.Marshal(message)
}

// ToolName 读取工具定义中的非空名称。
func ToolName(toolJSON json.RawMessage) (string, error) {
	var tool struct {
		Name string `json:"name"`
	}
	strictErrors, err := strictjson.UnmarshalStrict(toolJSON, &tool, strictjson.DisallowDuplicateFields)
	if err != nil || len(strictErrors) != 0 || tool.Name == "" {
		return "", errors.New("invalid MCP tool definition in catalog")
	}

	return tool.Name, nil
}

// RewriteToolName 替换工具定义的名称，保留工具描述、Schema 和扩展字段。
func RewriteToolName(toolJSON json.RawMessage, exposedName string) (json.RawMessage, error) {
	tool, err := catalogObject(toolJSON)
	if err != nil {
		return nil, fmt.Errorf("decode MCP tool: %w", err)
	}

	name, err := json.Marshal(exposedName)
	if err != nil {
		return nil, err
	}

	tool["name"] = name

	return json.Marshal(tool)
}

// ExtractToolsPage 从 JSON 或 SSE 读取一个工具目录页。调用方负责关闭响应正文。
func ExtractToolsPage(resp *http.Response) ([]json.RawMessage, string, error) {
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected MCP tools response status %d", resp.StatusCode)
	}

	for _, encoding := range resp.Header.Values("Content-Encoding") {
		if !strings.EqualFold(encoding, "identity") {
			return nil, "", errors.New("unsupported MCP tools response encoding")
		}
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, "", fmt.Errorf("parse MCP tools Content-Type: %w", err)
	}

	reader := &io.LimitedReader{R: resp.Body, N: maxCatalogBytes + 1}
	var data []byte
	switch mediaType {
	case "application/json":
		data, err = io.ReadAll(reader)
	case "text/event-stream":
		data, err = readToolsEvent(reader)
	default:
		return nil, "", errors.New("unsupported MCP tools response Content-Type")
	}

	if reader.N == 0 {
		return nil, "", errors.New("MCP tools response exceeds page size limit")
	}

	if err != nil {
		return nil, "", fmt.Errorf("read MCP tools page: %w", err)
	}

	return parseToolsPage(data)
}

// NewJSONRPCResultResponse 构造私有且不可缓存的本地 JSON-RPC 结果。
func NewJSONRPCResultResponse(id json.RawMessage, result any) (*http.Response, error) {
	body, err := json.Marshal(struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result"`
	}{Version: "2.0", ID: id, Result: result})
	if err != nil {
		return nil, fmt.Errorf("encode MCP result: %w", err)
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header: http.Header{
			"Content-Type":  {"application/json"},
			"Cache-Control": {"private, no-store"},
		},
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(bytes.NewReader(body)),
	}, nil
}

func readToolsEvent(reader io.Reader) ([]byte, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), maxCatalogBytes)
	scanner.Split(splitEventLine)
	var data []byte
	first := true
	for scanner.Scan() {
		line := scanner.Bytes()
		if first {
			line = bytes.TrimPrefix(line, []byte("\ufeff"))
			first = false
		}

		if len(line) != 0 {
			field, value, _ := bytes.Cut(line, []byte(":"))
			if bytes.Equal(field, []byte("data")) {
				data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
				data = append(data, '\n')
			}

			continue
		}

		if len(data) == 0 {
			continue
		}

		message, err := catalogObject(data)
		if err != nil {
			return nil, err
		}

		var method string
		if message["id"] == nil && message["result"] == nil && message["error"] == nil &&
			bytes.Equal(message["jsonrpc"], []byte(`"2.0"`)) && json.Unmarshal(message["method"], &method) == nil && method != "" {
			data = data[:0]
			continue
		}

		return data, nil
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return nil, io.ErrUnexpectedEOF
}

func parseToolsPage(data []byte) ([]json.RawMessage, string, error) {
	if !utf8.Valid(data) {
		return nil, "", errors.New("invalid UTF-8 MCP tools response")
	}

	message, err := catalogObject(data)
	if err != nil {
		return nil, "", fmt.Errorf("decode MCP tools response: %w", err)
	}

	if !bytes.Equal(message["jsonrpc"], []byte(`"2.0"`)) || !validMessageID(message["id"]) ||
		message["error"] != nil || message["method"] != nil {
		return nil, "", errors.New("expected a successful MCP JSON-RPC response")
	}

	result, err := catalogObject(message["result"])
	if err != nil {
		return nil, "", fmt.Errorf("decode MCP tools result: %w", err)
	}

	var tools []json.RawMessage
	if err := json.Unmarshal(result["tools"], &tools); err != nil || tools == nil {
		return nil, "", errors.New("MCP tools result must contain a tools array")
	}

	for _, tool := range tools {
		if _, err := ToolName(tool); err != nil {
			return nil, "", err
		}
	}

	var cursor string
	if raw := result["nextCursor"]; raw != nil {
		if err := json.Unmarshal(raw, &cursor); err != nil || bytes.Equal(raw, []byte("null")) {
			return nil, "", errors.New("MCP tools result contains an invalid nextCursor")
		}
	}

	return tools, cursor, nil
}

func catalogObject(data []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	strictErrors, err := strictjson.UnmarshalStrict(data, &object, strictjson.DisallowDuplicateFields)
	if err != nil {
		return nil, err
	}

	if len(strictErrors) != 0 || object == nil {
		return nil, errors.New("expected an object with unique member names")
	}

	return object, nil
}

// splitEventLine 按 SSE 规范识别 CRLF、LF 和 CR 三种行结束符。
func splitEventLine(data []byte, atEOF bool) (int, []byte, error) {
	ending := bytes.IndexAny(data, "\r\n")
	if ending < 0 {
		if atEOF && len(data) != 0 {
			return len(data), data, nil
		}

		return 0, nil, nil
	}

	end := ending + 1
	if data[ending] == '\r' {
		if end == len(data) && !atEOF {
			return 0, nil, nil
		}

		if end < len(data) && data[end] == '\n' {
			end++
		}
	}

	return end, data[:ending], nil
}
