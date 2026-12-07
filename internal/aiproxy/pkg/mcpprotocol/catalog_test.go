package mcpprotocol

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFilterCatalogResponse(t *testing.T) {
	for _, tt := range []struct {
		name, method, mediaType, body string
		toolsOnly                     bool
		want, absent                  []string
	}{
		{
			name: "JSON discovery strips listChanged and non-tool capabilities", method: MethodDiscover, mediaType: "application/json", toolsOnly: true,
			body:   `{"id":"discover","result":{"capabilities":{"tools":{"listChanged":true},"prompts":{},"resources":{}},"serverInfo":{"name":"docs"},"ttlMs":120000}}`,
			want:   []string{`"capabilities":{"tools":{}}`, `"serverInfo":{"name":"docs"}`, `"cacheScope":"private"`, `"ttlMs":0`},
			absent: []string{"listChanged", "prompts", "resources"},
		},
		{
			name: "JSON discovery without tools capability", method: MethodDiscover, mediaType: "application/json", toolsOnly: true,
			body:   `{"id":"discover","result":{"capabilities":{"prompts":{},"resources":{}},"serverInfo":{"name":"docs"}}}`,
			want:   []string{`"capabilities":{}`, `"serverInfo":{"name":"docs"}`, `"cacheScope":"private"`, `"ttlMs":0`},
			absent: []string{"tools", "prompts", "resources"},
		},
		{
			name: "JSON discovery for whole-route grant keeps capabilities", method: MethodDiscover, mediaType: "application/json", toolsOnly: false,
			body: `{"id":"discover","result":{"capabilities":{"tools":{"listChanged":true},"prompts":{},"resources":{}},"serverInfo":{"name":"docs"},"ttlMs":120000}}`,
			want: []string{`"listChanged":true`, `"prompts":{}`, `"resources":{}`, `"cacheScope":"private"`, `"ttlMs":0`},
		},
		{
			name: "JSON empty page", method: MethodListTools, mediaType: "application/json", toolsOnly: true,
			body: `{"id":"list","result":{"tools":[{"name":"hidden"}],"nextCursor":"opaque"}}`,
			want: []string{`"tools":[]`, `"nextCursor":"opaque"`}, absent: []string{"hidden"},
		},
		{
			name: "SSE frames", method: MethodListTools, mediaType: "text/event-stream", toolsOnly: true,
			body: "\ufeff: connected\r\n\r\nid: list-1\nevent: message\ndata: {\r" +
				`data: "id":1,"result":{"tools":[{"name":"read","inputSchema":{"type":"object"}},{"name":"hidden"}],"nextCursor":"opaque"}}` + "\r\r",
			want:   []string{": connected\n\nid: list-1\nevent: message\ndata: ", `"nextCursor":"opaque"`, `"inputSchema":{"type":"object"}`, `"name":"read"`},
			absent: []string{"hidden", "\r"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {tt.mediaType}, "Etag": {`"upstream"`}},
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}
			defer func() { _ = response.Body.Close() }()

			err := FilterCatalogResponse(response, tt.method, tt.toolsOnly, func(name string) bool { return name == "read" })
			if err != nil {
				t.Fatal(err)
			}

			data, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			for _, want := range tt.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("response %q is missing %q", data, want)
				}
			}

			for _, absent := range tt.absent {
				if strings.Contains(string(data), absent) {
					t.Errorf("response %q contains %q", data, absent)
				}
			}

			if response.Header.Get("ETag") != "" || response.Header.Get("Cache-Control") != "private, no-store" {
				t.Errorf("response retained upstream cache metadata: %v", response.Header)
			}
		})
	}
}

func TestFilterCatalogResponseRejectsInvalidToolsCapability(t *testing.T) {
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"discover","result":{"capabilities":{"tools":null}}}`)),
	}
	defer func() { _ = response.Body.Close() }()

	if err := FilterCatalogResponse(response, MethodDiscover, true, func(string) bool { return true }); err == nil {
		t.Fatal("FilterCatalogResponse(null tools capability) error = nil, want rejection")
	}
}

func TestFilterCatalogResponseRejectsAmbiguousToolNamesInSSE(t *testing.T) {
	const event = `data: {"id":1,"result":{"tools":[{"name":"read","name":"hidden"}]}}` + "\n\n"
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(event)),
	}
	defer func() { _ = response.Body.Close() }()

	err := FilterCatalogResponse(response, MethodListTools, true, func(name string) bool { return name == "read" })
	if err != nil {
		t.Fatal(err)
	}

	data, err := io.ReadAll(response.Body)
	if err == nil || len(data) != 0 {
		t.Fatalf("read invalid event = (%q, %v), want error without event data", data, err)
	}
}

func TestFilterCatalogResponseRejectsTruncatedSSEEvent(t *testing.T) {
	// 缺少事件终止空行，模拟上游流式响应在传输中途截断。
	const truncated = `data: {"id":1,"result":{"tools":[{"name":"hidden"}]}}` + "\n"
	response := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(truncated)),
	}
	defer func() { _ = response.Body.Close() }()

	err := FilterCatalogResponse(response, MethodListTools, true, func(name string) bool { return name == "read" })
	if err != nil {
		t.Fatal(err)
	}

	data, err := io.ReadAll(response.Body)
	if !errors.Is(err, io.ErrUnexpectedEOF) || len(data) != 0 {
		t.Fatalf("read truncated SSE = (%q, %v), want empty data and io.ErrUnexpectedEOF", data, err)
	}
}
