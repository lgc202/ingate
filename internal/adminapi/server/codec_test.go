package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
)

func TestJSONContractsRejectUnknownConstraints(t *testing.T) {
	for _, resource := range []struct {
		path         string
		body         string
		unknownField string
	}{
		{
			path:         "ai-backends",
			body:         `{"backendRef":{"name":"network"},"schema":{"name":"OpenAI"}}`,
			unknownField: `,"unknownPolicy":true`,
		},
		{
			path:         "model-routes",
			body:         `{"parentRefs":[{"name":"edge"}],"rules":[{"matches":[{}],"backendRefs":[{"name":"models"}]}]}`,
			unknownField: `,"unknownModelMatch":"private-model"`,
		},
		{
			path:         "mcp-routes",
			body:         `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"network"}],"path":"/mcp"}`,
			unknownField: `,"headers":[{"name":"Authorization","value":"private-token"}]`,
		},
	} {
		for _, mediaType := range []string{"application/json", "application/protojson", "text/json"} {
			t.Run(resource.path+"/"+mediaType, func(t *testing.T) {
				server, _, client := newTestServers()
				url := "/api/admin/v1/namespaces/team-a/" + resource.path
				post := func(body string) *httptest.ResponseRecorder {
					request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(body))
					request.Header.Set("Content-Type", mediaType)
					response := httptest.NewRecorder()
					server.ServeHTTP(response, request)

					return response
				}

				// 先证明除未知约束外的契约有效，避免因缺少必填字段而假通过。
				valid := post(resource.body)
				if valid.Code != http.StatusOK {
					t.Fatalf("valid %s = %d %s, want 200", url, valid.Code, valid.Body)
				}

				client.ClearActions()
				body := strings.TrimSuffix(resource.body, "}") + resource.unknownField + "}"
				response := post(body)

				if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "请求参数不合法") {
					t.Errorf("unknown constraint %s = %d %s, want 400/Chinese contract error", url, response.Code, response.Body)
				}

				if actions := client.Actions(); len(actions) != 0 {
					t.Errorf("unknown constraint %s made %d API calls, want 0", url, len(actions))
				}
			})
		}
	}
}

func TestOversizedJSONIsRejectedBeforeAuthentication(t *testing.T) {
	authCalls := 0
	authenticate := func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			authCalls++

			return next(ctx, request)
		}
	}
	httpServer, _, client := newTestServersWithAuthentication(authenticate)
	body := `{"displayName":"` + strings.Repeat("x", 2<<20) + `"}`

	for _, mediaType := range []string{"application/json", "application/protojson"} {
		t.Run(mediaType, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/admin/v1/namespaces/team-a/http-routes", strings.NewReader(body))
			request.Header.Set("Content-Type", mediaType)
			request.ContentLength = -1
			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, request)

			requireHTTPStatus(t, response, http.StatusRequestEntityTooLarge)
			assertErrorReason(t, response, "INVALID_ARGUMENT")
		})
	}

	if got := client.Actions(); authCalls != 0 || len(got) != 0 {
		t.Errorf("oversized requests caused %d authentication calls and API actions %v, want none", authCalls, got)
	}
}
