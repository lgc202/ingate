package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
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

	gatewayHandler := handler.NewGateway(resourcecrud.NewCRUD[gatewayv1alpha1.GatewaySpec](gateways, "gateway"))
	routeHandler := handler.NewHTTPRoute(resourcecrud.NewCRUD[gatewayv1alpha1.HTTPRouteSpec](routes, "httproute"))
	backendHandler := handler.NewBackend(resourcecrud.NewCRUD[gatewayv1alpha1.BackendSpec](backends, "backend"))
	aiBackendHandler := handler.NewAIBackend(aibackendservice.New(aiBackends, backends, credentials))
	modelRouteHandler := handler.NewModelRoute(resourcecrud.NewCRUD[gatewayv1alpha1.ModelRouteSpec](modelRoutes, "modelroute"))
	mcpBackendHandler := handler.NewMCPBackend(mcpbackendservice.New(mcpBackends, backends, credentials))
	mcpRouteHandler := handler.NewMCPRoute(resourcecrud.NewCRUD[gatewayv1alpha1.MCPRouteSpec](mcpRoutes, "mcproute"))
	consumerHandler := handler.NewConsumer(resourcecrud.NewCRUD[gatewayv1alpha1.ConsumerSpec](consumers, "consumer"))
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

func TestCreateGatewayGRPC(t *testing.T) {
	client, backend := newTestGRPCClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := client.CreateGateway(ctx, &adminv1.CreateGatewayRequest{Namespace: "team-a"})
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("CreateGateway(empty) code = %s, want InvalidArgument; error = %v", code, err)
	}

	if actions := backend.Actions(); len(actions) != 0 {
		t.Errorf("CreateGateway(empty) caused %d API Server calls, want 0", len(actions))
	}

	request := &adminv1.CreateGatewayRequest{
		Namespace:   "team-a",
		DisplayName: "订单网关",
		Listeners: []*adminv1.Listener{{
			Name:     "http",
			Protocol: adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTP,
			Port:     8080,
		}},
	}
	reply, err := client.CreateGateway(ctx, request)
	if err != nil {
		t.Fatalf("CreateGateway(public-gateway) error = %v, want nil", err)
	}

	if name := reply.GetGateway().GetName(); !strings.HasPrefix(name, "gateway-") {
		t.Errorf("created Gateway name = %q, want generated gateway ID", name)
	}

	second, err := client.CreateGateway(ctx, request)
	if err != nil {
		t.Fatalf("CreateGateway(duplicate display name) error = %v, want nil", err)
	}

	if second.GetGateway().GetName() == reply.GetGateway().GetName() || second.GetGateway().GetDisplayName() != "订单网关" {
		t.Errorf("CreateGateway(duplicate display name) = %v, want same display name and distinct ID", second)
	}

	// 资源标识冲突仍保持公开错误语义，但展示名称重复不产生冲突。
	backend.PrependReactor("create", "gateways", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Group: "gateway.ingate.io", Resource: "gateways"}, "generated-id")
	})
	_, err = client.CreateGateway(ctx, request)
	if status.Code(err) != codes.Aborted || kratoserrors.Reason(err) != "GATEWAY_ALREADY_EXISTS" {
		t.Errorf("CreateGateway(identity conflict) error = %v, want Aborted/GATEWAY_ALREADY_EXISTS", err)
	}

	backend.PrependReactor("create", "gateways", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("backend unavailable")
	})
	request.DisplayName = "另一个网关"
	_, err = client.CreateGateway(ctx, request)
	if code := status.Code(err); code != codes.Internal {
		t.Errorf("CreateGateway(backend failure) code = %s, want Internal; error = %v", code, err)
	}

	if message := status.Convert(err).Message(); message != "服务器内部错误" {
		t.Errorf("CreateGateway(backend failure) message = %q, want Chinese public error", message)
	}
}

func TestHTTPRouteAndBackendGRPC(t *testing.T) {
	connection, backend := newTestGRPCConnection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	routes := adminv1.NewHTTPRouteServiceClient(connection)
	_, err := routes.CreateHTTPRoute(ctx, &adminv1.CreateHTTPRouteRequest{Namespace: "team-a"})
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("CreateHTTPRoute(empty) code = %s, want InvalidArgument", code)
	}

	if actions := backend.Actions(); len(actions) != 0 {
		t.Errorf("CreateHTTPRoute(empty) caused %d API Server calls, want 0", len(actions))
	}

	route, err := routes.CreateHTTPRoute(ctx, &adminv1.CreateHTTPRouteRequest{
		Namespace:   "team-a",
		DisplayName: "订单路由",
		ParentRefs:  []*adminv1.ParentReference{{Name: "edge", SectionName: "http"}},
		Rules: []*adminv1.HTTPRouteRule{{
			Matches: []*adminv1.HTTPRouteMatch{{
				Path: &adminv1.PathMatch{Type: adminv1.PathMatchType_PATH_MATCH_TYPE_EXACT, Value: "/"},
			}},
			BackendRefs: []*adminv1.BackendReference{{Name: "backend"}},
		}},
	})
	if err != nil {
		t.Fatalf("CreateHTTPRoute(public) error = %v, want nil", err)
	}

	if !strings.HasPrefix(route.GetRoute().GetName(), "httproute-") || route.GetRoute().GetDisplayName() != "订单路由" {
		t.Errorf("CreateHTTPRoute() = %v, want generated name and 订单路由 display name", route.GetRoute())
	}

	backends := adminv1.NewBackendServiceClient(connection)
	createdBackend, err := backends.CreateBackend(ctx, &adminv1.CreateBackendRequest{
		Namespace:   "team-a",
		DisplayName: "订单后端",
		Endpoints: []*adminv1.Endpoint{{
			Address: "127.0.0.1",
			Port:    8080,
			Weight:  1,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBackend(backend) error = %v, want nil", err)
	}

	if !strings.HasPrefix(createdBackend.GetBackend().GetName(), "backend-") || createdBackend.GetBackend().GetDisplayName() != "订单后端" {
		t.Errorf("CreateBackend(backend) name = %q, want backend", createdBackend.GetBackend().GetName())
	}
}

func newTestGRPCClient(t *testing.T) (adminv1.GatewayServiceClient, *clientfake.Clientset) {
	t.Helper()
	connection, backend := newTestGRPCConnection(t)

	return adminv1.NewGatewayServiceClient(connection), backend
}

func newTestGRPCConnection(t *testing.T) (*grpc.ClientConn, *clientfake.Clientset) {
	t.Helper()

	_, grpcServer, backend := newTestServers()

	return connectTestGRPCServer(t, grpcServer), backend
}

func connectTestGRPCServer(t *testing.T, grpcServer *kratosgrpc.Server) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	done := make(chan error, 1)
	go func() {
		done <- grpcServer.Serve(listener)
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := grpcServer.Stop(ctx); err != nil {
			t.Errorf("stop gRPC server: %v", err)
		}

		select {
		case err := <-done:
			if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
				t.Errorf("serve gRPC: %v", err)
			}
		case <-ctx.Done():
			t.Error("gRPC server did not stop before deadline")
		}
	})

	connection, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatalf("create gRPC client: %v", err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Errorf("close gRPC client: %v", err)
		}
	})

	return connection
}
