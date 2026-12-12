package mcp

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/xds"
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
		{name: "wrong ID", body: strings.Replace(valid, `"id":"1"`, `"id":"other"`, 1), wantFailure: "response ID mismatch"},
		{name: "numeric ID", body: strings.Replace(valid, `"id":"1"`, `"id":1`, 1), wantFailure: "response ID mismatch"},
		{name: "wrong version", body: strings.Replace(valid, `"2.0"`, `"1.0"`, 1), wantFailure: "read upstream catalog response"},
		{name: "skips invalid names", body: strings.Replace(valid, `"tools":[`, `"tools":[null,{"name":""},{"name":"bad name"},{"name":42},`, 1)},
		{name: "null tools and cursor", body: `{"jsonrpc":"2.0","id":"1","result":{"tools":null,"nextCursor":null}}`, wantEmpty: true},
		{name: "invalid cursor", body: `{"jsonrpc":"2.0","id":"1","result":{"tools":[],"nextCursor":42}}`, wantFailure: "invalid upstream catalog result"},
		{name: "invalid encoding", body: valid, encoding: "gzip", wantFailure: "content encoding"},
		{name: "upstream failure", body: "private upstream error", status: http.StatusBadGateway, wantFailure: "HTTP status 502"},
		{name: "oversized JSON", body: strings.Repeat(" ", maxCatalogBytes) + valid, wantFailure: "read upstream catalog response"},
		{name: "oversized SSE", mediaType: "text/event-stream", body: strings.Repeat(": heartbeat\n\n", maxCatalogBytes/12) + "data: " + valid + "\n\n", wantFailure: "RPC error"},
		{name: "SSE result at EOF", mediaType: "text/event-stream", body: "data: " + valid + "\n"},
		{name: "truncated SSE JSON", mediaType: "text/event-stream", body: "data: " + valid[:len(valid)-1] + "\n", wantFailure: "read upstream catalog response"},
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

				msg, err := parseRequest(r.Header, raw)
				if err != nil || msg.method != methodListTools || string(msg.id) != `"1"` {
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
			proxy := New(Options{Client: client, Logger: slog.New(slog.DiscardHandler)})
			target := xds.MCPTarget{ToolPrefix: "team", BackendPath: "/catalog", TargetName: "target"}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()

			tools, err := proxy.listTargetTools(ctx, xds.MCPRoute{}, target)

			if calls != 1 {
				t.Errorf("upstream requests = %d, want a single tools/list POST", calls)
			}

			if tt.wantFailure != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantFailure) || strings.Contains(err.Error(), "private upstream error") || len(tools) != 0 {
					t.Fatalf("listTargetTools() = %s, %v, want error containing %q without leaking body", tools, err, tt.wantFailure)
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

func TestListTargetToolsBoundsAndFiltersCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, tools, next string
		wantTools, calls  int
		wantErr           bool
	}{
		{name: "duplicates and overlong names", tools: `{"name":"search"},{"name":"search"},{"name":"` + strings.Repeat("a", maxExposedToolNameBytes) + `"}`, wantTools: 1, calls: 1},
		{name: "maximum tools", tools: strings.Repeat(`{"name":"search"},`, maxTargetTools-1) + `{"name":"search"}`, wantTools: 1, calls: 1},
		{name: "too many upstream tools", tools: strings.Repeat(`{"name":"search"},`, maxTargetTools) + `{"name":"search"}`, calls: 1, wantErr: true},
		{name: "endless upstream pagination", next: "continue", calls: maxToolsPages, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"tools":[%s],"nextCursor":%q}}`, strconv.Itoa(calls), tc.tools, tc.next)

				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			proxy := New(Options{Client: client, Logger: slog.New(slog.DiscardHandler)})
			target := xds.MCPTarget{ToolPrefix: "tools", BackendPath: "/stream", TargetName: "target"}

			tools, err := proxy.listTargetTools(t.Context(), xds.MCPRoute{RouteName: "team-a/route"}, target)

			if len(tools) != tc.wantTools || calls != tc.calls || (err != nil) != tc.wantErr {
				t.Errorf("listTargetTools() tools/calls/error = %d/%d/%v, want %d/%d/error=%t", len(tools), calls, err, tc.wantTools, tc.calls, tc.wantErr)
			}
		})
	}
}
