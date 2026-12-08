package mcpprotocol

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRewriteToolCallPreservesRequestFieldsAndMirrorsName(t *testing.T) {
	const original = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","extensions":[1],"params":{"name":"team__天气","arguments":{"number":9007199254740993},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","trace":"kept"}}}`
	for _, name := range []string{"search", "天气", " padded ", "=?base64?literal?="} {
		body, err := RewriteToolCallRequest([]byte(original), name)
		if err != nil {
			t.Fatalf("RewriteToolCallRequest(%q): %v", name, err)
		}

		headers := http.Header{}
		headers.Set("MCP-Protocol-Version", Version)
		headers.Set("Mcp-Method", MethodCallTool)
		headers.Set("Mcp-Name", EncodeNameHeader(name))
		message, err := ParseMessage(headers, body)
		if err != nil || message.Name != name || string(message.ID) != "9007199254740993" {
			t.Errorf("ParseMessage(rewritten %q) = %+v, %v, want preserved ID and rewritten name", name, message, err)
		}

		for _, field := range []string{`"extensions":[1]`, `"arguments":{"number":9007199254740993}`, `"trace":"kept"`} {
			if !strings.Contains(string(body), field) {
				t.Errorf("RewriteToolCallRequest(%q) lost %s in %s", name, field, body)
			}
		}
	}
}

func TestParseMessageRetainsListCursorAndID(t *testing.T) {
	headers := http.Header{}
	headers.Set("MCP-Protocol-Version", Version)
	headers.Set("Mcp-Method", MethodListTools)
	for _, tc := range []struct {
		raw       string
		hasCursor bool
	}{
		{raw: `""`},
		{raw: `null`},
		{raw: `"opaque-next"`, hasCursor: true},
		{raw: `123`, hasCursor: true},
	} {
		body := `{"jsonrpc":"2.0","id":"kept","method":"tools/list","params":{"cursor":` + tc.raw + `,"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		message, err := ParseMessage(headers, []byte(body))
		if err != nil || message.HasCursor != tc.hasCursor || string(message.ID) != `"kept"` {
			t.Errorf("ParseMessage(cursor %s) = %+v, %v, want HasCursor=%t and ID kept", tc.raw, message, err, tc.hasCursor)
		}
	}
}

func TestExtractToolsPageValidatesJSONAndSSE(t *testing.T) {
	const valid = `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"search","description":"kept","inputSchema":{"type":"object"}}],"nextCursor":"next"}}`
	const notification = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`
	for _, tc := range []struct {
		name, mediaType, body string
		bad                   bool
	}{
		{name: "JSON", mediaType: "application/json; charset=utf-8", body: valid},
		{name: "SSE", mediaType: "text/event-stream", body: ": heartbeat\r\n\r\ndata: " + notification + "\r\n\r\ndata: " + valid + "\r\n\r\n"},
		{name: "missing ID", mediaType: "application/json", body: strings.Replace(valid, `"id":1,`, "", 1), bad: true},
		{name: "wrong version", mediaType: "application/json", body: strings.Replace(valid, "2.0", "1.0", 1), bad: true},
		{name: "upstream error", mediaType: "text/event-stream", body: "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":-32603}}\n\n", bad: true},
		{name: "duplicate keys", mediaType: "application/json", body: strings.Replace(valid, `"id":1,`, `"id":1,"id":2,`, 1), bad: true},
		{name: "invalid tool", mediaType: "application/json", body: strings.Replace(valid, `"name":"search"`, `"name":null`, 1), bad: true},
		{name: "invalid cursor", mediaType: "application/json", body: strings.Replace(valid, `"next"`, "42", 1), bad: true},
		{name: "oversize JSON", mediaType: "application/json", body: strings.Repeat(" ", maxCatalogBytes) + valid, bad: true},
		{name: "oversize SSE", mediaType: "text/event-stream", body: strings.Repeat(": heartbeat\n\n", maxCatalogBytes/12) + "data: " + valid + "\n\n", bad: true},
		{name: "incomplete SSE", mediaType: "text/event-stream", body: "data: " + valid + "\n", bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {tc.mediaType}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			tools, next, err := ExtractToolsPage(response)
			if tc.bad {
				if err == nil {
					t.Fatal("ExtractToolsPage() accepted invalid upstream response")
				}

				return
			}

			if err != nil || len(tools) != 1 || next != "next" {
				t.Fatalf("ExtractToolsPage() = (%s, %q, %v), want one tool and next cursor", tools, next, err)
			}

			tool, err := RewriteToolName(tools[0], "team__search")
			if err != nil || !strings.Contains(string(tool), `"name":"team__search"`) ||
				!strings.Contains(string(tool), `"description":"kept"`) || !strings.Contains(string(tool), `"inputSchema":{"type":"object"}`) {
				t.Errorf("RewriteToolName() = %s, %v, want rewritten name and original definition", tool, err)
			}
		})
	}
}
