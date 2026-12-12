package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	"k8s.io/apimachinery/pkg/runtime"
	corefake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	k8stesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/server"
	accesslogservice "github.com/lgc202/ingate/internal/adminapi/service/accesslog"
	aibackendservice "github.com/lgc202/ingate/internal/adminapi/service/aibackend"
	consumerkeyservice "github.com/lgc202/ingate/internal/adminapi/service/consumerkey"
	mcpbackendservice "github.com/lgc202/ingate/internal/adminapi/service/mcpbackend"
	resourcecrud "github.com/lgc202/ingate/internal/adminapi/service/resource"
	mysqlstore "github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

const createGatewayBody = `{"displayName":"订单网关","listeners":[{"name":"http","protocol":"LISTENER_PROTOCOL_HTTP","port":8080}]}`

func TestBusinessHTTPDoesNotExposeDefaultMux(t *testing.T) {
	previous := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = previous })
	calls := 0
	http.HandleFunc("/unintended-debug/", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	})
	httpServer, _, _ := newTestServers()

	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/unintended-debug/", nil))

	if response.Code != http.StatusNotFound || calls != 0 {
		t.Errorf("unregistered business path = status %d/default mux calls %d, want 404/0", response.Code, calls)
	}
}

func TestCreateGatewayHTTP(t *testing.T) {
	httpServer, _, _ := newTestServers()

	response := postGateway(httpServer, createGatewayBody, "application/json")
	if response.Code != http.StatusOK {
		t.Fatalf("POST /api/admin/v1/namespaces/team-a/gateways status = %d, want 200; body = %s", response.Code, response.Body.String())
	}

	var reply adminv1.CreateGatewayReply
	if err := protojson.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode CreateGatewayReply: %v; body = %s", err, response.Body.String())
	}

	if name := reply.GetGateway().GetName(); !strings.HasPrefix(name, "gateway-") {
		t.Errorf("created Gateway name = %q, want generated gateway ID", name)
	}

	response = postGateway(httpServer, createGatewayBody, "application/json")
	if response.Code != http.StatusOK {
		t.Errorf("POST duplicate Gateway status = %d, want 200; body = %s", response.Code, response.Body.String())
	}
}

func TestCreateGatewayHTTPProtoJSON(t *testing.T) {
	httpServer, _, _ := newTestServers()

	response := postGateway(httpServer, createGatewayBody, "application/protojson")
	if response.Code != http.StatusOK {
		t.Fatalf("POST /api/admin/v1/namespaces/team-a/gateways with ProtoJSON status = %d, want 200; body = %s", response.Code, response.Body.String())
	}

	var reply adminv1.CreateGatewayReply
	if err := protojson.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode ProtoJSON CreateGatewayReply: %v", err)
	}

	if name := reply.GetGateway().GetName(); !strings.HasPrefix(name, "gateway-") {
		t.Errorf("created Gateway name = %q, want generated gateway ID", name)
	}

	response = postGateway(httpServer, createGatewayBody, "application/protojson")
	if response.Code != http.StatusOK {
		t.Errorf("POST duplicate Gateway with ProtoJSON status = %d, want 200; body = %s", response.Code, response.Body.String())
	}
}

func TestCreateGatewayHTTPRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "invalid contract", body: `{}`},
		{name: "obsolete name field", body: `{"name":"manual-id","listeners":[{"name":"http","protocol":"LISTENER_PROTOCOL_HTTP","port":8080}]}`},
		{name: "malformed JSON", body: `{"name":`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpServer, _, client := newTestServers()
			response := postGateway(httpServer, tt.body, "application/json")
			if response.Code != http.StatusBadRequest {
				t.Errorf("POST invalid Gateway status = %d, want 400; body = %s", response.Code, response.Body.String())
			}

			if !strings.Contains(response.Body.String(), "请求参数不合法") {
				t.Errorf("POST invalid Gateway body = %s, want Chinese public error", response.Body.String())
			}

			if actions := client.Actions(); len(actions) != 0 {
				t.Errorf("POST invalid Gateway caused %d API Server calls, want 0", len(actions))
			}
		})
	}
}

func TestCreateGatewayHTTPHidesBackendError(t *testing.T) {
	httpServer, _, client := newTestServers()
	client.PrependReactor("create", "gateways", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("backend unavailable")
	})

	response := postGateway(httpServer, createGatewayBody, "application/json")
	if response.Code != http.StatusInternalServerError {
		t.Errorf("POST Gateway with failed backend status = %d, want 500", response.Code)
	}

	if strings.Contains(response.Body.String(), "backend unavailable") {
		t.Errorf("POST Gateway with failed backend leaked backend error: %s", response.Body.String())
	}
}

func TestCreateGatewayHTTPOldPathNotRegistered(t *testing.T) {
	httpServer, _, client := newTestServers()
	request := httptest.NewRequest(http.MethodPost, "/v1/gateways", strings.NewReader(createGatewayBody))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Errorf("POST /v1/gateways status = %d, want 404", response.Code)
	}

	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("POST /v1/gateways caused %d API Server calls, want 0", len(actions))
	}
}

func TestAdminAPIAuthenticationSelection(t *testing.T) {
	reject := func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(context.Context, any) (any, error) {
			return nil, kratoserrors.Unauthorized("AUTH_SESSION_REQUIRED", "请先登录")
		}
	}
	httpServer, _, client := newTestServersWithAuthentication(reject)

	response := postGateway(httpServer, createGatewayBody, "application/json")
	if response.Code != http.StatusUnauthorized {
		t.Errorf("POST Gateway without Session status = %d, want 401", response.Code)
	}

	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("POST Gateway without Session caused %d API Server calls, want 0", len(actions))
	}

	for _, path := range []string{
		"/api/admin/v1/namespaces/team-a/http-routes",
		"/api/admin/v1/namespaces/team-a/backends",
		"/api/admin/v1/namespaces/team-a/mcp-backends/tools:discoverTools",
	} {
		response = requestResource(httpServer, http.MethodPost, path, `{}`)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("POST %s without Session status = %d, want 401", path, response.Code)
		}
	}

	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("POST resources without Session caused %d API Server calls, want 0", len(actions))
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/admin/v1/accounts/me:changePassword",
		strings.NewReader(`{"currentPassword":"admin","newPassword":"new-password"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	httpServer.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("POST ChangePassword without Session status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/admin/v1/auth/login", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	httpServer.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Errorf("POST invalid Login without Session status = %d, want 400", response.Code)
	}
}

func newTestServers() (*kratoshttp.Server, *kratosgrpc.Server, *clientfake.Clientset) {
	allow := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }

	return newTestServersWithAuthentication(allow)
}

func newTestServersWithAuthentication(authentication kratosmiddleware.Middleware) (
	*kratoshttp.Server,
	*kratosgrpc.Server,
	*clientfake.Clientset,
) {
	return newTestServersWithStore(authentication, nil)
}

func newTestServersWithStore(
	authentication kratosmiddleware.Middleware,
	store *mysqlstore.Store,
) (*kratoshttp.Server, *kratosgrpc.Server, *clientfake.Clientset) {
	return newTestServersWithCredential(authentication, store, handler.NewCredential(nil))
}

func newTestServersWithCredential(
	authentication kratosmiddleware.Middleware,
	store *mysqlstore.Store,
	credential *handler.CredentialHandler,
) (*kratoshttp.Server, *kratosgrpc.Server, *clientfake.Clientset) {
	return newTestServersWithHandlers(authentication, store, handler.NewNamespace(nil), credential, nil)
}

func newTestServersWithHandlers(
	authentication kratosmiddleware.Middleware,
	store *mysqlstore.Store,
	namespace *handler.NamespaceHandler,
	credential *handler.CredentialHandler,
	accessLog *handler.AccessLogHandler,
) (*kratoshttp.Server, *kratosgrpc.Server, *clientfake.Clientset) {
	credentials := repository.NewCredential(corefake.NewSimpleClientset().CoreV1(), metadatafake.NewSimpleMetadataClient(runtime.NewScheme()))
	return newTestServersWithUpstreamCredentials(authentication, store, namespace, credential, accessLog, credentials)
}

func newTestServersWithUpstreamCredentials(
	authentication kratosmiddleware.Middleware,
	store *mysqlstore.Store,
	namespace *handler.NamespaceHandler,
	credential *handler.CredentialHandler,
	accessLog *handler.AccessLogHandler,
	credentials *repository.Credential,
) (*kratoshttp.Server, *kratosgrpc.Server, *clientfake.Clientset) {
	if accessLog == nil {
		accessLog = handler.NewAccessLog(accesslogservice.New(repository.NewAccessLog(nil)))
	}

	client := clientfake.NewSimpleClientset()
	gateways := repository.NewGateway(client.GatewayV1alpha1(), store)
	routes := repository.NewHTTPRoute(client.GatewayV1alpha1(), store)
	backends := repository.NewBackend(client.GatewayV1alpha1(), store)
	aiBackends := repository.NewAIBackend(client.GatewayV1alpha1(), store)
	modelRoutes := repository.NewModelRoute(client.GatewayV1alpha1(), store)
	mcpBackends := repository.NewMCPBackend(client.GatewayV1alpha1(), store)
	mcpRoutes := repository.NewMCPRoute(client.GatewayV1alpha1(), store)
	consumerKeys := repository.NewConsumerKey(client.GatewayV1alpha1())
	consumers := repository.NewConsumer(client.GatewayV1alpha1())

	gatewayService := resourcecrud.NewCRUD[gatewayv1alpha1.GatewaySpec](gateways, "gateway")
	routeService := resourcecrud.NewCRUD[gatewayv1alpha1.HTTPRouteSpec](routes, "httproute")
	backendService := resourcecrud.NewCRUD[gatewayv1alpha1.BackendSpec](backends, "backend")
	modelRouteService := resourcecrud.NewCRUD[gatewayv1alpha1.ModelRouteSpec](modelRoutes, "modelroute")
	mcpRouteService := resourcecrud.NewCRUD[gatewayv1alpha1.MCPRouteSpec](mcpRoutes, "mcproute")
	consumerService := resourcecrud.NewCRUD[gatewayv1alpha1.ConsumerSpec](consumers, "consumer")
	gatewayHandler := handler.NewGateway(&gatewayService)
	routeHandler := handler.NewHTTPRoute(&routeService)
	backendHandler := handler.NewBackend(&backendService)
	aiBackendHandler := handler.NewAIBackend(aibackendservice.New(aiBackends, backends, credentials))
	modelRouteHandler := handler.NewModelRoute(&modelRouteService)
	mcpBackendHandler := handler.NewMCPBackend(mcpbackendservice.New(mcpBackends, backends, credentials))
	mcpRouteHandler := handler.NewMCPRoute(&mcpRouteService)
	consumerHandler := handler.NewConsumer(&consumerService)
	consumerKeyHandler := handler.NewConsumerKey(consumerkeyservice.New(consumerKeys, consumers))

	config := &conf.Server{
		Http: &conf.Server_HTTP{
			Addr:    "127.0.0.1:0",
			Timeout: durationpb.New(5 * time.Second),
		},
		Grpc: &conf.Server_GRPC{
			Addr:    "127.0.0.1:0",
			Timeout: durationpb.New(5 * time.Second),
		},
	}

	handlers := server.Handlers{
		AccessLog:   accessLog,
		Gateway:     gatewayHandler,
		HTTPRoute:   routeHandler,
		Backend:     backendHandler,
		AIBackend:   aiBackendHandler,
		ModelRoute:  modelRouteHandler,
		MCPBackend:  mcpBackendHandler,
		MCPRoute:    mcpRouteHandler,
		Account:     handler.NewAccount(nil),
		Namespace:   namespace,
		Credential:  credential,
		ConsumerKey: consumerKeyHandler,
		Consumer:    consumerHandler,
	}
	chain := server.NewMiddlewareChain(slog.New(slog.NewTextHandler(io.Discard, nil)), authentication)
	httpServer, grpcServer := server.New(config, handlers, chain)

	return httpServer, grpcServer, client
}

func postGateway(httpServer *kratoshttp.Server, body, mediaType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/admin/v1/namespaces/team-a/gateways", strings.NewReader(body))
	request.Header.Set("Content-Type", mediaType)
	request.Header.Set("Accept", mediaType)

	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, request)

	return response
}
