package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type authenticationTestTransport func(*http.Request) (*http.Response, error)

func (f authenticationTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestBackendAuthenticationOverHTTP(t *testing.T) {
	for _, style := range []struct {
		header string
		prefix string
	}{
		{header: "Authorization", prefix: "Bearer "},
		{header: "X-API-Key", prefix: "Token "},
	} {
		t.Run(style.header, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const ref, key = "authentication/team-a/key", "private-provider-key"
				config := configtest.LoadFixture(t, "../../pkg/aidataplane/testdata/v1.json")
				resources := configtest.Resources(t, *config)
				for _, resource := range resources {
					if target := resource.GetModelRule().GetTarget(); target != nil {
						target.AuthenticationRef = ref
						target.AuthenticationHeader = style.header
						target.AuthenticationPrefix = style.prefix
					}

					if route := resource.GetMcpRoute(); route != nil {
						target := route.Targets[0].GetEndpoint()
						target.AuthenticationRef = ref
						target.AuthenticationHeader = style.header
						target.AuthenticationPrefix = style.prefix
					}
				}

				credential := &aidataplanev1.Resource{
					Name: ref, Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{ApiKey: key}},
				}
				source := configtest.New(t)
				source.PublishResources(t, append(resources, credential))
				loader := startServerTestLoader(t, source)
				var logs bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				calls := 0
				transport := authenticationTestTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					if got := req.Header.Values(style.header); !slices.Equal(got, []string{style.prefix + key}) {
						t.Errorf("upstream %s did not receive exactly one configured authentication value", req.URL.Path)
					}

					if style.header != "Authorization" && req.Header.Get("Authorization") != "" {
						t.Errorf("upstream %s retained the client's authorization", req.URL.Path)
					}

					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{}`)),
					}, nil
				})
				server := newModelLoggingServer(t, loader, logger, transport, nil)

				for _, wantStatus := range []int{http.StatusOK, http.StatusServiceUnavailable} {
					for _, req := range []struct {
						protocol string
						path     string
						body     string
					}{
						{protocol: "model", path: aidataplane.ModelChatCompletionsPath, body: `{"model":"coding"}`},
						{protocol: "mcp", path: "/mcp", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`},
					} {
						request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, req.path, strings.NewReader(req.body))
						request.Header.Set(aidataplane.EntryProtocolHeader, req.protocol)
						request.Header.Set(aidataplane.ListenerPortHeader, "8080")
						request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
						request.Header.Set("Authorization", "Bearer forged-client-key")
						request.Header.Add(style.header, "forged")
						request.Header.Add(style.header, "another-forged-value")
						if req.protocol == "mcp" {
							request.Header.Set("Mcp-Method", "tools/call")
							request.Header.Set("Mcp-Name", "target-0__search")
							request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
							request.Header.Set("Content-Type", "application/json")
							request.Header.Set("Accept", "application/json, text/event-stream")
						}

						response := httptest.NewRecorder()
						server.ServeHTTP(response, request)
						if response.Code != wantStatus {
							t.Errorf("%s authentication HTTP status = %d, want %d", req.protocol, response.Code, wantStatus)
						}

						if strings.Contains(response.Body.String(), key) {
							t.Errorf("%s authentication response exposed the provider key", req.protocol)
						}
					}

					// 两条路由的认证引用保留在目标上，只撤销 ADS 凭据资源。
					source.PublishResources(t, resources)
					synctest.Wait()
				}

				if calls != 2 || strings.Contains(logs.String(), key) {
					t.Errorf("upstream calls = %d, want 2, and logs must omit the provider key", calls)
				}
			})
		})
	}
}
