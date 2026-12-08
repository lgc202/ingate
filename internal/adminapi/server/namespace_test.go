package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corefake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	namespaceservice "github.com/lgc202/ingate/internal/adminapi/service/namespace"
)

// TestResourceNamespaceHTTPBoundary 核对生成的路径绑定、请求校验及原有入口移除。
// 后端为 fake Client；它验证管理请求的空间传递，不替代 API Server 存储测试。
func TestResourceNamespaceHTTPBoundary(t *testing.T) {
	tests := []struct {
		path string
		body string
	}{
		{path: "gateways", body: `{"listeners":[{"name":"http","protocol":"LISTENER_PROTOCOL_HTTP","port":8080}]}`},
		{path: "backends", body: `{"endpoints":[{"address":"example.com","port":8080,"weight":1}]}`},
		{path: "http-routes", body: `{"parentRefs":[{"name":"edge"}],"rules":[{"backendRefs":[{"name":"network"}]}]}`},
		{path: "ai-backends", body: `{"backendRef":{"name":"network"},"schema":{"name":"OpenAI"}}`},
		{path: "model-routes", body: `{"parentRefs":[{"name":"edge"}],"rules":[{"backendRefs":[{"name":"models"}]}]}`},
		{path: "mcp-routes", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"network"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			httpServer, _, client := newTestServers()
			// 原生 HTTP 绑定以路径为目标，不允许 body 切换到其它空间。
			body := `{"namespace":"team-b",` + tt.body[1:]
			path := "/api/admin/v1/namespaces/team-a/" + tt.path
			response := requestResource(httpServer, http.MethodPost, path, body)
			requireHTTPStatus(t, response, http.StatusOK)
			actions := client.Actions()
			if len(actions) != 1 {
				t.Fatalf("POST %s API actions = %v, want one create", path, actions)
			}

			create, ok := actions[0].(clienttesting.CreateAction)
			if !ok {
				t.Fatalf("POST %s action = %T, want CreateAction", path, actions[0])
			}

			object, err := meta.Accessor(create.GetObject())
			if err != nil {
				t.Fatalf("POST %s object metadata error = %v, want nil", path, err)
			}

			if create.GetNamespace() != "team-a" || object.GetNamespace() != "team-a" {
				t.Errorf("POST %s action/object namespace = %q/%q, want team-a/team-a", path, create.GetNamespace(), object.GetNamespace())
			}

			client.ClearActions()

			for _, namespace := range []string{"Team-A", "team.a", "-team"} {
				response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/"+namespace+"/"+tt.path, tt.body)
				requireHTTPStatus(t, response, http.StatusBadRequest)
			}

			for _, request := range []struct{ method, suffix string }{
				{method: http.MethodPost},
				{method: http.MethodGet},
				{method: http.MethodGet, suffix: "/resource"},
				{method: http.MethodPut, suffix: "/resource"},
				{method: http.MethodDelete, suffix: "/resource"},
			} {
				response := requestResource(httpServer, request.method, "/api/admin/v1/"+tt.path+request.suffix, tt.body)
				requireHTTPStatus(t, response, http.StatusNotFound)
			}

			if actions := client.Actions(); len(actions) != 0 {
				t.Errorf("invalid namespace or legacy %s requests API actions = %v, want none", tt.path, actions)
			}
		})
	}
}

func TestNamespaceCreateAndListHTTP(t *testing.T) {
	httpServer, _, core := namespaceTestServers(allowNamespaceRequest)
	createdAt := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	core.PrependReactor("create", "namespaces", func(action clienttesting.Action) (bool, runtime.Object, error) {
		ns := action.(clienttesting.CreateAction).GetObject().(*corev1.Namespace).DeepCopy()
		if ns.Name == "existing" {
			return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "namespaces"}, ns.Name)
		}

		ns.ResourceVersion = "11"
		ns.CreationTimestamp = metav1.NewTime(createdAt)
		ns.Status.Phase = corev1.NamespaceActive

		return true, ns, nil
	})
	core.PrependReactor("list", "namespaces", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.NamespaceList{
			ListMeta: metav1.ListMeta{Continue: "cursor-2"},
			Items: []corev1.Namespace{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "default",
						ResourceVersion:   "1",
						CreationTimestamp: metav1.NewTime(createdAt),
					},
					Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "dev",
						ResourceVersion:   "2",
						CreationTimestamp: metav1.NewTime(createdAt),
					},
					Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
				},
			},
		}, nil
	})

	created := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces", `{"name":"staging"}`)
	requireHTTPStatus(t, created, http.StatusOK)
	var createReply adminv1.CreateNamespaceReply
	decodeReply(t, created, &createReply)
	ns := createReply.GetNamespace()
	if ns.GetName() != "staging" || ns.GetPhase() != "Active" || ns.GetVersion() != "11" || !ns.GetCreateTime().AsTime().Equal(createdAt) {
		t.Errorf("CreateNamespace(staging) = %v, want Active staging version 11", ns)
	}

	duplicate := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces", `{"name":"existing"}`)
	requireHTTPStatus(t, duplicate, http.StatusConflict)
	if !strings.Contains(duplicate.Body.String(), "NAMESPACE_ALREADY_EXISTS") {
		t.Errorf("CreateNamespace(existing) body = %s, want NAMESPACE_ALREADY_EXISTS", duplicate.Body.String())
	}

	listed := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces?page_size=2&page_token=cursor-1", "")
	requireHTTPStatus(t, listed, http.StatusOK)
	var listReply adminv1.ListNamespacesReply
	decodeReply(t, listed, &listReply)
	if len(listReply.GetNamespaces()) != 2 || listReply.GetNamespaces()[1].GetName() != "dev" || listReply.GetNextPageToken() != "cursor-2" {
		t.Errorf("ListNamespaces() = %v, want default, dev and cursor-2", &listReply)
	}
}

func TestNamespaceValidationAndAuthHTTPAndGRPC(t *testing.T) {
	httpServer, grpcServer, core := namespaceTestServers(allowNamespaceRequest)
	for _, body := range []string{`{}`, `{"name":""}`, `{"name":"Bad_NS"}`, `{"name":"-team"}`, `{"name":"team.a"}`} {
		response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces", body)
		requireHTTPStatus(t, response, http.StatusBadRequest)
	}

	invalidPageSize := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces?page_size=201", "")
	requireHTTPStatus(t, invalidPageSize, http.StatusBadRequest)

	client := adminv1.NewNamespaceServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err := client.CreateNamespace(t.Context(), &adminv1.CreateNamespaceRequest{Name: "Bad_NS"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateNamespace(invalid gRPC) error = %v, want InvalidArgument", err)
	}

	if len(core.Actions()) != 0 {
		t.Errorf("invalid namespace requests reached storage: %v", core.Actions())
	}

	deny := func(kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(context.Context, any) (any, error) {
			return nil, kratoserrors.Unauthorized("UNAUTHENTICATED", "需要登录")
		}
	}
	deniedHTTP, deniedGRPC, deniedCore := namespaceTestServers(deny)
	response := requestResource(deniedHTTP, http.MethodGet, "/api/admin/v1/namespaces", "")
	requireHTTPStatus(t, response, http.StatusUnauthorized)

	deniedClient := adminv1.NewNamespaceServiceClient(connectTestGRPCServer(t, deniedGRPC))
	_, err = deniedClient.ListNamespaces(t.Context(), &adminv1.ListNamespacesRequest{})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("ListNamespaces(unauthenticated gRPC) error = %v, want Unauthenticated", err)
	}

	if len(deniedCore.Actions()) != 0 {
		t.Errorf("unauthenticated namespace requests reached storage: %v", deniedCore.Actions())
	}
}

func namespaceTestServers(authentication kratosmiddleware.Middleware) (
	*kratoshttp.Server,
	*kratosgrpc.Server,
	*corefake.Clientset,
) {
	core := corefake.NewClientset()
	namespaces := repository.NewNamespace(core.CoreV1())
	namespaceHandler := handler.NewNamespace(namespaceservice.New(namespaces))
	httpServer, grpcServer, _ := newTestServersWithHandlers(authentication, nil, namespaceHandler, handler.NewCredential(nil), nil)

	return httpServer, grpcServer, core
}

func allowNamespaceRequest(next kratosmiddleware.Handler) kratosmiddleware.Handler {
	return next
}
