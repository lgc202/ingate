package mcpprotocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// RewriteToolCall replaces the name in a validated tools/call, preserving the
// ID, arguments and extension fields. The message is used for a single forward.
func (m Message) RewriteToolCall(upstreamName string) ([]byte, error) {
	name, _ := json.Marshal(upstreamName)
	m.params["name"] = name
	params, err := json.Marshal(m.params)
	if err != nil {
		return nil, err
	}

	m.fields["params"] = params

	return json.Marshal(m.fields)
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
