package mcpprotocol

import (
	"net/http"
	"strings"
	"testing"
)

func TestRewriteToolCallPreservesRequestFieldsAndMirrorsName(t *testing.T) {
	const original = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/list","method":"tools/call","extensions":[1],"params":{"name":"unrelated","name":"team__天气","arguments":{"number":9007199254740993},"_meta":{"io.modelcontextprotocol/protocolVersion":"invalid","io.modelcontextprotocol/protocolVersion":"2026-07-28","trace":"kept"}}}`
	for _, name := range []string{"search", "天气", " padded ", "=?base64?literal?="} {
		headers := http.Header{}
		headers.Set("MCP-Protocol-Version", Version)
		headers.Set("Mcp-Method", MethodCallTool)
		headers.Set("Mcp-Name", EncodeNameHeader("team__天气"))
		originalMessage, err := ParseMessage(headers, []byte(original))
		if err != nil {
			t.Fatalf("ParseMessage(original): %v", err)
		}

		body, err := originalMessage.RewriteToolCall(name)
		if err != nil {
			t.Fatalf("RewriteToolCall(%q): %v", name, err)
		}

		headers.Set("Mcp-Name", EncodeNameHeader(name))
		message, err := ParseMessage(headers, body)
		if err != nil || message.Name != name || string(message.ID) != "9007199254740993" {
			t.Errorf("ParseMessage(rewritten %q) = %+v, %v, want preserved ID and rewritten name", name, message, err)
		}

		for _, field := range []string{`"tools/list"`, `"unrelated"`, `"invalid"`} {
			if strings.Contains(string(body), field) {
				t.Errorf("RewriteToolCall(%q) kept shadowed value %s", name, field)
			}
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
