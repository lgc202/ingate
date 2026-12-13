package mcp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestParseRequestValidation(t *testing.T) {
	const valid = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"weather","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	for _, tt := range []struct {
		name, body string
		change     func(http.Header)
		code       int
	}{
		{name: "valid", body: valid},
		{name: "literal sentinel prefix", body: strings.Replace(valid, "weather", "=?base64?weather", 1), change: func(h http.Header) { h.Set("Mcp-Name", "=?base64?weather") }},
		{name: "encoded name", body: valid, change: func(h http.Header) {
			h.Set("Mcp-Name", "=?base64?"+base64.StdEncoding.EncodeToString([]byte("weather"))+"?=")
		}},
		{name: "unicode name", body: strings.Replace(valid, "weather", "天气", 1), change: func(h http.Header) { h.Set("Mcp-Name", "=?base64?5aSp5rCU?=") }},
		{name: "literal sentinel", body: strings.Replace(valid, "weather", "=?base64?literal?=", 1), change: func(h http.Header) {
			h.Set("Mcp-Name", "=?base64?"+base64.StdEncoding.EncodeToString([]byte("=?base64?literal?="))+"?=")
		}},
		{name: "unclosed sentinel", body: valid, change: func(h http.Header) { h.Set("Mcp-Name", "=?base64?broken") }, code: codeHeaderMismatch},
		{name: "malformed base64", body: valid, change: func(h http.Header) { h.Set("Mcp-Name", "=?base64?%%%?=") }, code: codeHeaderMismatch},
		{name: "missing version", body: valid, change: func(h http.Header) { h.Del("MCP-Protocol-Version") }, code: codeHeaderMismatch},
		{name: "unsupported version", body: valid, change: func(h http.Header) { h.Set("MCP-Protocol-Version", "2025-11-25") }, code: codeUnsupportedProtocolVersion},
		{name: "duplicate version", body: valid, change: func(h http.Header) { h.Add("MCP-Protocol-Version", Version) }, code: codeHeaderMismatch},
		{name: "joined version", body: valid, change: func(h http.Header) { h.Set("MCP-Protocol-Version", Version+", "+Version) }, code: codeHeaderMismatch},
		{name: "missing method", body: valid, change: func(h http.Header) { h.Del("Mcp-Method") }, code: codeHeaderMismatch},
		{name: "duplicate method", body: valid, change: func(h http.Header) { h.Add("Mcp-Method", "tools/call") }, code: codeHeaderMismatch},
		{name: "mismatched method", body: valid, change: func(h http.Header) { h.Set("Mcp-Method", "tools/list") }, code: codeHeaderMismatch},
		{name: "missing body name", body: strings.Replace(valid, `"name":"weather",`, "", 1), code: codeHeaderMismatch},
		{name: "null body name", body: strings.Replace(valid, `"name":"weather"`, `"name":null`, 1), code: codeHeaderMismatch},
		{name: "numeric body name", body: strings.Replace(valid, `"name":"weather"`, `"name":42`, 1), code: codeHeaderMismatch},
		{name: "missing name", body: valid, change: func(h http.Header) { h.Del("Mcp-Name") }, code: codeHeaderMismatch},
		{name: "duplicate name", body: valid, change: func(h http.Header) { h.Add("Mcp-Name", "weather") }, code: codeHeaderMismatch},
		{name: "mismatched name", body: valid, change: func(h http.Header) { h.Set("Mcp-Name", "other") }, code: codeHeaderMismatch},
		{name: "unsafe unencoded name", body: strings.Replace(valid, "weather", "天气", 1), change: func(h http.Header) { h.Set("Mcp-Name", "天气") }, code: codeHeaderMismatch},
		{name: "mismatched body version", body: strings.Replace(valid, Version, "2025-11-25", 1), code: codeHeaderMismatch},
		{name: "missing body metadata", body: `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`, code: codeHeaderMismatch},
		{name: "null id", body: strings.Replace(valid, `"id":7`, `"id":null`, 1), code: codeInvalidRequest},
		{name: "boolean id", body: strings.Replace(valid, `"id":7`, `"id":true`, 1), code: codeInvalidRequest},
		{name: "fractional id", body: strings.Replace(valid, `"id":7`, `"id":1.5`, 1), code: codeInvalidRequest},
		{name: "response envelope", body: `{"jsonrpc":"2.0","id":7,"result":{}}`, code: codeInvalidRequest},
		{name: "mixed request response", body: strings.Replace(valid, `"id":7`, `"id":7,"result":{}`, 1), code: codeInvalidRequest},
		{name: "duplicate top-level key", body: strings.Replace(valid, `"method":"tools/call"`, `"method":"tools/list","method":"tools/call"`, 1), code: codeInvalidRequest},
		{name: "duplicate params key", body: strings.Replace(valid, `"name":"weather"`, `"name":"unrelated","name":"weather"`, 1), code: codeInvalidRequest},
		{name: "duplicate metadata key", body: strings.Replace(valid, `"2026-07-28"`, `"2026-07-28","io.modelcontextprotocol/protocolVersion":"2026-07-28"`, 1), code: codeInvalidRequest},
		{name: "null payload", body: "null", code: codeInvalidRequest},
		{name: "batch", body: "[" + valid + "]", code: codeInvalidRequest},
		{name: "invalid json", body: "{", code: codeParseError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			header := http.Header{}
			header.Set("MCP-Protocol-Version", Version)
			header.Set("Mcp-Method", "tools/call")
			header.Set("Mcp-Name", "weather")
			header.Set("Mcp-Param-Unrecognized", "=?base64?unknown?=")
			if tt.change != nil {
				tt.change(header)
			}

			body := []byte(tt.body)
			original := bytes.Clone(body)

			_, err := parseRequest(header, body)

			if tt.code == 0 {
				if err != nil {
					t.Fatalf("parseRequest() = %v", err)
				}
			} else {
				protocolErr, ok := errors.AsType[*protocolError](err)
				if !ok || protocolErr.code != tt.code {
					t.Fatalf("parseRequest() = %v, want code %d", err, tt.code)
				}
			}

			if !bytes.Equal(body, original) {
				t.Fatal("parseRequest modified original bytes")
			}
		})
	}
}

func TestRewriteToolCallPreservesRequestFieldsAndMirrorsName(t *testing.T) {
	const original = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","extensions":[1],"params":{"name":"team__天气","arguments":{"number":9007199254740993},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","trace":"kept"}}}`
	for _, name := range []string{"search", "天气", " padded ", "=?base64?literal?="} {
		headers := http.Header{}
		headers.Set("MCP-Protocol-Version", Version)
		headers.Set("Mcp-Method", methodCallTool)
		headers.Set("Mcp-Name", encodeNameHeader("team__天气"))
		originalMessage, err := parseRequest(headers, []byte(original))
		if err != nil {
			t.Fatalf("parseRequest(original): %v", err)
		}

		body, err := originalMessage.rewriteToolCall(name)
		if err != nil {
			t.Fatalf("rewriteToolCall(%q): %v", name, err)
		}

		headers.Set("Mcp-Name", encodeNameHeader(name))
		msg, err := parseRequest(headers, body)
		if err != nil || msg.name != name || string(msg.id) != "9007199254740993" {
			t.Errorf("parseRequest(rewritten %q) = %+v, %v, want preserved ID and rewritten name", name, msg, err)
		}

		for _, field := range []string{`"extensions":[1]`, `"arguments":{"number":9007199254740993}`, `"trace":"kept"`} {
			if !strings.Contains(string(body), field) {
				t.Errorf("rewriteToolCall(%q) lost %s in %s", name, field, body)
			}
		}
	}
}

func TestParseRequestRetainsListCursorAndID(t *testing.T) {
	headers := http.Header{}
	headers.Set("MCP-Protocol-Version", Version)
	headers.Set("Mcp-Method", methodListTools)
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
		msg, err := parseRequest(headers, []byte(body))
		if err != nil || msg.hasCursor != tc.hasCursor || string(msg.id) != `"kept"` {
			t.Errorf("parseRequest(cursor %s) = %+v, %v, want hasCursor=%t and ID kept", tc.raw, msg, err, tc.hasCursor)
		}
	}
}
