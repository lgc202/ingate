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

	strictjson "sigs.k8s.io/json"
)

const maxCatalogBytes = 1 << 20

type catalogBody struct {
	io.Reader
	io.Closer
}

// FilterCatalogResponse 输出与本次授权一致的服务能力和工具目录。
// JSON 正文和每个 SSE 事件各限 1 MiB。保留工具原始定义和分页游标，关闭共享缓存。
func FilterCatalogResponse(response *http.Response, method string, toolsOnly bool, allowsTool func(string) bool) error {
	response.Header.Set("Cache-Control", "private, no-store")
	if response.StatusCode >= http.StatusBadRequest {
		return nil
	}

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected MCP catalog response status %d", response.StatusCode)
	}

	for _, encoding := range response.Header.Values("Content-Encoding") {
		if !strings.EqualFold(encoding, "identity") {
			return errors.New("unsupported MCP catalog response encoding")
		}
	}

	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return fmt.Errorf("parse MCP catalog Content-Type: %w", err)
	}

	filter := func(data []byte) ([]byte, error) {
		return filterCatalogMessage(data, method, toolsOnly, allowsTool)
	}
	var body io.Reader
	var length int64 = -1
	switch mediaType {
	case "application/json":
		data, err := io.ReadAll(io.LimitReader(response.Body, maxCatalogBytes+1))
		if err != nil {
			return fmt.Errorf("read MCP catalog: %w", err)
		}

		if len(data) > maxCatalogBytes {
			return errors.New("MCP catalog response exceeds size limit")
		}

		filtered, err := filter(data)
		if err != nil {
			return err
		}

		body = bytes.NewReader(filtered)
		length = int64(len(filtered))
	case "text/event-stream":
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 4096), maxCatalogBytes)
		scanner.Split(splitEventLine)
		body = &catalogEventReader{scanner: scanner, filter: filter, firstLine: true}
	default:
		return fmt.Errorf("unsupported MCP catalog Content-Type %q", mediaType)
	}

	for _, header := range []string{"Content-Length", "ETag", "Last-Modified", "Expires", "Age", "Content-Digest", "Repr-Digest", "Digest", "Content-MD5"} {
		response.Header.Del(header)
	}

	response.Header.Set("Content-Type", mediaType)
	response.Header.Del("Content-Encoding")
	response.Body = catalogBody{Reader: body, Closer: response.Body}
	response.ContentLength = length

	return nil
}

func filterCatalogMessage(data []byte, method string, toolsOnly bool, allowsTool func(string) bool) ([]byte, error) {
	message, err := catalogObject(data)
	if err != nil {
		return nil, fmt.Errorf("decode MCP catalog message: %w", err)
	}

	raw, ok := message["result"]
	if !ok {
		return json.Marshal(message)
	}

	result, err := catalogObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode MCP catalog result: %w", err)
	}

	if bytes.Equal(result["resultType"], []byte(`"input_required"`)) {
		if toolsOnly && (result["tools"] != nil || result["capabilities"] != nil) {
			return nil, errors.New("unexpected MCP catalog fields in input request")
		}

		return json.Marshal(message)
	}

	if method == MethodListTools && toolsOnly {
		tools, err := filterTools(result["tools"], allowsTool)
		if err != nil {
			return nil, err
		}

		result["tools"] = tools
	}

	if method == MethodDiscover && toolsOnly {
		capabilities, err := catalogObject(result["capabilities"])
		if err != nil {
			return nil, fmt.Errorf("decode MCP server capabilities: %w", err)
		}

		filteredCapabilities := make(map[string]json.RawMessage, 1)
		if toolsCapability, ok := capabilities["tools"]; ok {
			if _, err := catalogObject(toolsCapability); err != nil {
				return nil, fmt.Errorf("decode MCP tools capability: %w", err)
			}

			// 指定工具授权路径只支持发现、列表、调用和 ping，不公布工具变更通知等附加能力。
			filteredCapabilities["tools"] = json.RawMessage(`{}`)
		}

		filtered, err := json.Marshal(filteredCapabilities)
		if err != nil {
			return nil, fmt.Errorf("encode MCP server capabilities: %w", err)
		}

		result["capabilities"] = filtered
	}

	result["ttlMs"] = json.RawMessage(`0`)
	result["cacheScope"] = json.RawMessage(`"private"`)
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode MCP catalog result: %w", err)
	}

	message["result"] = encoded

	return json.Marshal(message)
}

func filterTools(data json.RawMessage, allowsTool func(string) bool) (json.RawMessage, error) {
	var tools []json.RawMessage
	if err := json.Unmarshal(data, &tools); err != nil {
		return nil, fmt.Errorf("decode MCP tools: %w", err)
	}

	if tools == nil {
		return nil, errors.New("MCP tool catalog must be an array")
	}

	allowed := tools[:0]
	for _, raw := range tools {
		var tool struct {
			Name string `json:"name"`
		}
		strictErrors, err := strictjson.UnmarshalStrict(raw, &tool, strictjson.DisallowDuplicateFields)
		if err != nil || len(strictErrors) != 0 || tool.Name == "" {
			return nil, errors.New("invalid MCP tool definition in catalog")
		}

		if allowsTool(tool.Name) {
			allowed = append(allowed, raw)
		}
	}

	return json.Marshal(allowed)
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
