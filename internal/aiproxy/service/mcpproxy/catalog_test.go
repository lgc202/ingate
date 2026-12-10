package mcpproxy

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestCatalogTransportReadsAndValidatesPages(t *testing.T) {
	const valid = `{"jsonrpc":"2.0","id":"1","result":{"tools":[{"name":"search","description":"kept","inputSchema":{"type":"object"},"vendor":{"integer":9007199254740993}}]}}`
	const notification = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`
	for _, tt := range []struct {
		name        string
		mediaType   string
		body        string
		status      int
		encoding    string
		wantFailure string
		wantEmpty   bool
	}{
		{name: "JSON", mediaType: "application/json; charset=utf-8", body: valid},
		{name: "SSE ignores notification", mediaType: "text/event-stream", body: ": heartbeat\r\n\r\ndata: " + notification + "\r\n\r\ndata: " + valid + "\r\n\r\n"},
		{name: "wrong ID", body: strings.Replace(valid, `"id":"1"`, `"id":"other"`, 1), wantFailure: "response_id_mismatch"},
		{name: "numeric ID", body: strings.Replace(valid, `"id":"1"`, `"id":1`, 1), wantFailure: "response_id_mismatch"},
		{name: "wrong version", body: strings.Replace(valid, `"2.0"`, `"1.0"`, 1), wantFailure: "upstream_read"},
		{name: "skips invalid names", body: strings.Replace(valid, `"tools":[`, `"tools":[null,{"name":""},{"name":"bad name"},{"name":42},`, 1)},
		{name: "null tools and cursor", body: `{"jsonrpc":"2.0","id":"1","result":{"tools":null,"nextCursor":null}}`, wantEmpty: true},
		{name: "invalid cursor", body: `{"jsonrpc":"2.0","id":"1","result":{"tools":[],"nextCursor":42}}`, wantFailure: "invalid_result"},
		{name: "invalid encoding", body: valid, encoding: "gzip", wantFailure: "upstream_encoding"},
		{name: "upstream failure", body: "private upstream error", status: http.StatusBadGateway, wantFailure: "upstream_status"},
		{name: "oversized JSON", body: strings.Repeat(" ", maxCatalogBytes) + valid, wantFailure: "upstream_read"},
		{name: "oversized SSE", mediaType: "text/event-stream", body: strings.Repeat(": heartbeat\n\n", maxCatalogBytes/12) + "data: " + valid + "\n\n", wantFailure: "upstream_rpc_error"},
		{name: "SSE result at EOF", mediaType: "text/event-stream", body: "data: " + valid + "\n"},
		{name: "truncated SSE JSON", mediaType: "text/event-stream", body: "data: " + valid[:len(valid)-1] + "\n", wantFailure: "upstream_read"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/catalog" || r.Header.Get(aidataplane.TargetHeader) != "target" ||
					r.Header.Get("Accept-Encoding") != "identity" || r.Header.Get("Cache-Control") != "no-store" {
					t.Errorf("wrong catalog request %s %s %v", r.Method, r.URL, r.Header)
				}

				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}

				message, err := mcpprotocol.ParseMessage(r.Header, raw)
				if err != nil || message.Method != mcpprotocol.MethodListTools || string(message.ID) != `"1"` {
					t.Errorf("catalog request = %s, %v, want tools/list with ID 1", raw, err)
				}

				status := tt.status
				if status == 0 {
					status = http.StatusOK
				}

				headers := http.Header{"Mcp-Session-Id": {"ignored"}}
				mediaType := tt.mediaType
				if mediaType == "" {
					mediaType = "application/json"
				}

				headers.Set("Content-Type", mediaType)
				if tt.encoding != "" {
					headers.Set("Content-Encoding", tt.encoding)
				}

				return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})}
			service := New(nil, client, slog.New(slog.DiscardHandler))
			target := aiconfig.MCPTarget{ToolPrefix: "team", BackendPath: "/catalog", TargetName: "target"}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()

			tools, err := service.listTargetTools(ctx, aiconfig.MCPRouteView{}, target)

			if calls != 1 {
				t.Errorf("upstream requests = %d, want a single tools/list POST", calls)
			}

			if tt.wantFailure != "" {
				if err == nil || catalogFailureKind(ctx, err) != tt.wantFailure || len(tools) != 0 {
					t.Fatalf("listTargetTools() = %s, %v, want %s", tools, err, tt.wantFailure)
				}

				return
			}

			if tt.wantEmpty {
				if err != nil || tools == nil || len(tools) != 0 {
					t.Errorf("listTargetTools() = %s, %v, want successful empty catalog", tools, err)
				}

				return
			}

			want := `{"description":"kept","inputSchema":{"type":"object"},"name":"team__search","vendor":{"integer":9007199254740993}}`
			if err != nil || len(tools) != 1 || string(tools[0]) != want {
				t.Errorf("listTargetTools() = %s, %v, want %s", tools, err, want)
			}
		})
	}
}
