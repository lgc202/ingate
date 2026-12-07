package mcpproxy

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
)

func TestForwardScopesCatalogAndCallsByConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		config := fixtureConfig(t)
		service, source := runTestService(t, config)
		resources := configtest.Resources(t, *config)
		for _, resource := range resources {
			if route := resource.GetMcpRoute(); route != nil {
				route.RequireConsumerAuth = true
				route.Grants = []*aidataplanev1.MCPRouteGrant{
					{ConsumerName: "catalog-reader", Tools: []string{"search"}},
					{ConsumerName: "document-reader", Tools: []string{"read"}},
					{ConsumerName: "whole-route"},
				}
			}
		}

		for _, consumer := range []string{"catalog-reader", "document-reader", "whole-route"} {
			resources = append(resources, &aidataplanev1.Resource{
				Name: "consumer-key/team-a/" + consumer,
				Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
					Namespace:    "team-a",
					Name:         consumer,
					ConsumerName: consumer,
					KeyHash:      fmt.Sprintf("%x", sha256.Sum256([]byte(consumer+"-token"))),
				}},
			})
		}

		source.PublishResources(t, resources)
		synctest.Wait()

		calls := 0
		service.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Header.Get("Authorization") != "" {
				t.Error("consumer key reached the upstream")
			}

			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}

			var result string
			switch request.Header.Get("Mcp-Method") {
			case "server/discover":
				result = `{"capabilities":{"tools":{"listChanged":true},"prompts":{},"resources":{}},"ttlMs":30000,"cacheScope":"public"}`
			case "prompts/list":
				result = `{"prompts":[{"name":"summary"}]}`
			case "tools/call":
				result = `{"content":[{"type":"text","text":"ok"}]}`
			default:
				result = `{"tools":[{"name":"search"}],"nextCursor":"opaque","ttlMs":30000,"cacheScope":"public"}`
				if strings.Contains(string(body), `"cursor":"opaque"`) {
					result = `{"tools":[{"name":"read"}]}`
				}
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"public"}},
				Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":` + result + `}`)),
			}, nil
		})

		for _, tt := range []struct {
			consumer, method, name, body string
			tools                        []string
			cursor                       string
			wantContains                 []string
			wantAbsent                   []string
			denied                       bool
		}{
			{
				consumer: "catalog-reader", method: "server/discover",
				body:         `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
				wantContains: []string{`"capabilities":{"tools":{}}`, `"cacheScope":"private"`, `"ttlMs":0`},
				wantAbsent:   []string{"listChanged", "prompts", "resources"},
			},
			{
				consumer: "whole-route", method: "server/discover",
				body:         `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
				wantContains: []string{`"listChanged":true`, `"prompts":{}`, `"resources":{}`, `"cacheScope":"private"`, `"ttlMs":0`},
			},
			{
				consumer: "catalog-reader", method: "prompts/list",
				body:   `{"jsonrpc":"2.0","id":1,"method":"prompts/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
				denied: true,
			},
			{
				consumer: "whole-route", method: "prompts/list",
				body:         `{"jsonrpc":"2.0","id":1,"method":"prompts/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
				wantContains: []string{`"name":"summary"`},
			},
			{consumer: "catalog-reader", method: "tools/list", body: testMCPBody, tools: []string{"search"}, cursor: "opaque"},
			{consumer: "document-reader", method: "tools/list", body: testMCPBody, cursor: "opaque"},
			{consumer: "document-reader", method: "tools/list", body: strings.Replace(testMCPBody, `"params":{`, `"params":{"cursor":"opaque",`, 1), tools: []string{"read"}},
			{consumer: "catalog-reader", method: "tools/call", name: "search", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`},
			{consumer: "document-reader", method: "tools/call", name: "search", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, denied: true},
		} {
			before := calls
			header := testMCPHeaders()
			header.Set("Mcp-Method", tt.method)
			if tt.name != "" {
				header.Set("Mcp-Name", tt.name)
			}

			header.Set("Authorization", "Bearer "+tt.consumer+"-token")
			response, route, err := service.Forward(t.Context(), RequestParams{
				ListenerPort: 8080, HostName: "gateway/team-a/public/listener/api",
				Method: http.MethodPost, Path: "/mcp", Header: header, Body: []byte(tt.body),
			})
			if route.ConsumerName != tt.consumer || route.MCPMethod != tt.method || route.MCPName != tt.name {
				t.Errorf("Forward(%s, %s) route = %+v, want consumer %q, method %q, name %q",
					tt.consumer, tt.method, route, tt.consumer, tt.method, tt.name)
			}

			if tt.denied {
				if !errors.Is(err, ErrForbidden) || response != nil || calls != before {
					t.Errorf("Forward(%s, %s) = (%v, %v), upstream calls = %d, want forbidden without forwarding", tt.consumer, tt.method, response, err, calls-before)
				}

				continue
			}

			if err != nil {
				t.Fatalf("Forward(%s, %s) error = %v", tt.consumer, tt.method, err)
			}

			data := readResponse(t, response)
			if tt.method != "tools/list" {
				if calls != before+1 {
					t.Errorf("Forward(%s, %s) upstream calls = %d, want 1", tt.consumer, tt.method, calls-before)
				}

				if tt.method == "tools/call" && !strings.Contains(string(data), `"text":"ok"`) {
					t.Errorf("Forward(%s, %s) body = %s, want a successful call", tt.consumer, tt.name, data)
				}

				for _, want := range tt.wantContains {
					if !strings.Contains(string(data), want) {
						t.Errorf("Forward(%s, %s) body = %s, missing %q", tt.consumer, tt.method, data, want)
					}
				}

				for _, absent := range tt.wantAbsent {
					if strings.Contains(string(data), absent) {
						t.Errorf("Forward(%s, %s) body = %s, must not contain %q", tt.consumer, tt.method, data, absent)
					}
				}

				if tt.method == "server/discover" && response.Header.Get("Cache-Control") != "private, no-store" {
					t.Errorf("Forward(%s, %s) Cache-Control = %q, want private, no-store", tt.consumer, tt.method, response.Header.Get("Cache-Control"))
				}

				continue
			}

			var catalog struct {
				Result struct {
					Tools      []struct{ Name string }
					NextCursor string
					CacheScope string
					TTL        int `json:"ttlMs"`
				}
			}
			if err := json.Unmarshal(data, &catalog); err != nil {
				t.Fatalf("decode catalog(%s): %v", tt.consumer, err)
			}

			var names []string
			for _, tool := range catalog.Result.Tools {
				names = append(names, tool.Name)
			}

			if !slices.Equal(names, tt.tools) || catalog.Result.NextCursor != tt.cursor {
				t.Errorf("catalog(%s) tools = %v, cursor = %q, want %v and %q", tt.consumer, names, catalog.Result.NextCursor, tt.tools, tt.cursor)
			}

			if catalog.Result.CacheScope != "private" || catalog.Result.TTL != 0 || response.Header.Get("Cache-Control") != "private, no-store" {
				t.Errorf("catalog(%s) caching does not reflect caller authorization", tt.consumer)
			}
		}
	})
}
