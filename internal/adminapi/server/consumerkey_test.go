package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestConsumerKeyHTTPAndGRPCLifecycle(t *testing.T) {
	httpServer, grpcServer, client := newTestServers()
	client.PrependReactor("create", "consumers", func(action k8stesting.Action) (bool, runtime.Object, error) {
		obj := action.(k8stesting.CreateAction).GetObject().(*gatewayv1alpha1.Consumer)
		obj.UID = "client-uid"

		return false, nil, nil
	})

	consumerReq := httptest.NewRequest(http.MethodPost, "/api/admin/v1/namespaces/team-a/consumers",
		strings.NewReader(`{"displayName":"研发测试客户端"}`))
	consumerReq.Header.Set("Content-Type", "application/json")
	consumerResp := httptest.NewRecorder()
	httpServer.ServeHTTP(consumerResp, consumerReq)
	if consumerResp.Code != http.StatusOK {
		t.Fatalf("POST /consumers = %d, %s", consumerResp.Code, consumerResp.Body.String())
	}

	var consumerPayload struct {
		Consumer struct {
			Name string `json:"name"`
		} `json:"consumer"`
	}
	if err := json.Unmarshal(consumerResp.Body.Bytes(), &consumerPayload); err != nil || consumerPayload.Consumer.Name == "" {
		t.Fatalf("decode consumer = %+v, %v", consumerPayload, err)
	}

	consumerName := consumerPayload.Consumer.Name

	// 模拟 API Server 自动填充 resourceVersion 与创建时间。
	client.PrependReactor("create", "consumerkeys", func(action k8stesting.Action) (bool, runtime.Object, error) {
		createAction := action.(k8stesting.CreateAction)
		obj := createAction.GetObject().(*gatewayv1alpha1.ConsumerKey)
		obj.ResourceVersion = "v1"
		obj.CreationTimestamp = metav1.NewTime(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

		return false, nil, nil
	})

	// 1. HTTP Create 返回一次性明文密钥，API Server 仅保存不可逆 SHA-256 哈希。
	expiresAt := "2027-01-01T00:00:00Z"
	createReq := httptest.NewRequest(
		http.MethodPost,
		"/api/admin/v1/namespaces/team-a/consumer-keys",
		strings.NewReader(`{"displayName":"研发测试密钥","consumerName":"`+consumerName+`","expiresAt":"`+expiresAt+`"}`),
	)
	createReq.Header.Set("Content-Type", "application/json")
	createResp := httptest.NewRecorder()
	httpServer.ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusOK {
		t.Fatalf("POST /consumer-keys status = %d, body = %s, want 200", createResp.Code, createResp.Body.String())
	}

	if got := createResp.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("CreateConsumerKey() Cache-Control = %q, want no-store", got)
	}

	var createdPayload struct {
		ConsumerKey struct {
			Namespace    string `json:"namespace"`
			Name         string `json:"name"`
			DisplayName  string `json:"displayName"`
			KeyPrefix    string `json:"keyPrefix"`
			Disabled     bool   `json:"disabled"`
			ConsumerName string `json:"consumerName"`
			ExpiresAt    string `json:"expiresAt"`
			Version      string `json:"version"`
		} `json:"consumerKey"`
		PlaintextKey string `json:"plaintextKey"`
	}
	if err := json.Unmarshal(createResp.Body.Bytes(), &createdPayload); err != nil {
		t.Fatalf("decode create response: %v", err)
	}

	if !strings.HasPrefix(createdPayload.PlaintextKey, "sk-ig-") || len(createdPayload.PlaintextKey) != 49 {
		t.Fatalf("plaintextKey format invalid: len=%d", len(createdPayload.PlaintextKey))
	}

	if createdPayload.ConsumerKey.KeyPrefix != createdPayload.PlaintextKey[:12] {
		t.Errorf("keyPrefix = %q, want %q", createdPayload.ConsumerKey.KeyPrefix, createdPayload.PlaintextKey[:12])
	}

	stored, err := client.GatewayV1alpha1().ConsumerKeys("team-a").Get(t.Context(), createdPayload.ConsumerKey.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("stored ConsumerKey not found: %v", err)
	}

	sum := sha256.Sum256([]byte(createdPayload.PlaintextKey))
	wantHash := "sha256:" + hex.EncodeToString(sum[:])
	if stored.Spec.KeyHash != wantHash {
		t.Errorf("stored KeyHash = %q, want %q", stored.Spec.KeyHash, wantHash)
	}

	if len(stored.OwnerReferences) != 1 || stored.OwnerReferences[0].UID != "client-uid" ||
		stored.OwnerReferences[0].Name != consumerName {
		t.Fatalf("stored owner references = %v, want issued consumer instance", stored.OwnerReferences)
	}

	// 2. HTTP Get & List 绝不返回明文或哈希。
	getReq := httptest.NewRequest(http.MethodGet, "/api/admin/v1/namespaces/team-a/consumer-keys/"+createdPayload.ConsumerKey.Name, nil)
	getResp := httptest.NewRecorder()
	httpServer.ServeHTTP(getResp, getReq)
	if getResp.Code != http.StatusOK {
		t.Fatalf("GET /consumer-keys/{name} status = %d, body = %s", getResp.Code, getResp.Body.String())
	}

	if strings.Contains(getResp.Body.String(), createdPayload.PlaintextKey) || strings.Contains(getResp.Body.String(), wantHash) {
		t.Fatalf("GET response leaked secret or hash: %s", getResp.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet,
		"/api/admin/v1/namespaces/team-a/consumer-keys?consumerName="+consumerName, nil)
	listResp := httptest.NewRecorder()
	httpServer.ServeHTTP(listResp, listReq)
	if listResp.Code != http.StatusOK {
		t.Fatalf("GET /consumer-keys status = %d, body = %s", listResp.Code, listResp.Body.String())
	}

	if strings.Contains(listResp.Body.String(), createdPayload.PlaintextKey) || strings.Contains(listResp.Body.String(), wantHash) {
		t.Fatalf("LIST response leaked secret or hash: %s", listResp.Body.String())
	}

	actions := client.Actions()
	listAction, ok := actions[len(actions)-1].(k8stesting.ListAction)
	if !ok || listAction.GetResource().Resource != "consumerkeys" {
		t.Fatalf("last action = %v, want list consumerkeys", actions[len(actions)-1])
	}

	selector := listAction.GetListRestrictions().Fields
	if selector == nil || !selector.Matches(fields.Set{
		"spec.consumerName": consumerName, "metadata.ownerReferences.uid": "client-uid",
	}) || selector.Matches(fields.Set{
		"spec.consumerName": consumerName, "metadata.ownerReferences.uid": "previous-uid",
	}) || selector.Matches(fields.Set{
		"spec.consumerName": "other-consumer", "metadata.ownerReferences.uid": "client-uid",
	}) {
		t.Errorf("ListConsumerKeys field selector = %v, want only %q with its current UID", selector, consumerName)
	}

	badFilter := httptest.NewRequest(http.MethodGet,
		"/api/admin/v1/namespaces/team-a/consumer-keys?consumerName=team-b/client-a", nil)
	badFilterResp := httptest.NewRecorder()
	httpServer.ServeHTTP(badFilterResp, badFilter)
	if badFilterResp.Code != http.StatusBadRequest {
		t.Fatalf("ListConsumerKeys(cross namespace name) = %d, want 400", badFilterResp.Code)
	}

	// 3. gRPC Update 支持停用、清空过期时间与版本冲突检查。
	grpcClient := adminv1.NewConsumerKeyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err = grpcClient.UpdateConsumerKey(t.Context(), &adminv1.UpdateConsumerKeyRequest{
		Namespace:   "team-a",
		Name:        createdPayload.ConsumerKey.Name,
		Version:     "wrong-version",
		DisplayName: "并发冲突",
	})
	if status.Code(err) != codes.Aborted && status.Code(err) != codes.FailedPrecondition && status.Code(err) != codes.AlreadyExists {
		t.Fatalf("UpdateConsumerKey(stale version) code = %v (err=%v), want conflict error", status.Code(err), err)
	}

	updatedReply, err := grpcClient.UpdateConsumerKey(t.Context(), &adminv1.UpdateConsumerKeyRequest{
		Namespace:   "team-a",
		Name:        createdPayload.ConsumerKey.Name,
		Version:     createdPayload.ConsumerKey.Version,
		DisplayName: "研发测试密钥-停用",
		Disabled:    true,
		ExpiresAt:   nil,
	})
	if err != nil {
		t.Fatalf("UpdateConsumerKey() error = %v, want nil", err)
	}

	if !updatedReply.GetConsumerKey().GetDisabled() || updatedReply.GetConsumerKey().GetExpiresAt() != nil || updatedReply.GetConsumerKey().GetConsumerName() != consumerName {
		t.Fatalf("UpdateConsumerKey() = %+v, want disabled=true, expiresAt=nil, original consumer", updatedReply.GetConsumerKey())
	}

	// 4. Delete 后再次 Get 返回 NotFound。
	if _, err := grpcClient.DeleteConsumerKey(t.Context(), &adminv1.DeleteConsumerKeyRequest{
		Namespace: "team-a",
		Name:      createdPayload.ConsumerKey.Name,
	}); err != nil {
		t.Fatalf("DeleteConsumerKey() error = %v, want nil", err)
	}

	if _, err := grpcClient.GetConsumerKey(t.Context(), &adminv1.GetConsumerKeyRequest{
		Namespace: "team-a",
		Name:      createdPayload.ConsumerKey.Name,
	}); status.Code(err) != codes.NotFound {
		t.Errorf("GetConsumerKey(deleted) code = %v, want NotFound", status.Code(err))
	}
}

func TestModelRouteAuthenticationRoundTripViaAdminAPI(t *testing.T) {
	httpServer, _, client := newTestServers()

	client.PrependReactor("create", "modelroutes", func(action k8stesting.Action) (bool, runtime.Object, error) {
		obj := action.(k8stesting.CreateAction).GetObject().(*gatewayv1alpha1.ModelRoute)
		obj.ResourceVersion = "1"
		obj.CreationTimestamp = metav1.NewTime(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

		return false, nil, nil
	})

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/admin/v1/namespaces/team-a/model-routes",
		strings.NewReader(`{
			"displayName":"受保护模型路由",
			"authentication":{"mode":"CLIENT_AUTH_MODE_REQUIRED","grants":[{"consumerName":"client-a","models":["coding"]}]},
			"parentRefs":[{"name":"edge"}],
			"rules":[{"backendRefs":[{"name":"deepseek"}]}]
		}`),
	)
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	httpServer.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("POST /model-routes status = %d, body = %s, want 200", resp.Code, resp.Body.String())
	}

	if !strings.Contains(resp.Body.String(), `"CLIENT_AUTH_MODE_REQUIRED"`) {
		t.Fatalf("POST /model-routes response missing CLIENT_AUTH_MODE_REQUIRED: %s", resp.Body.String())
	}

	list, err := client.GatewayV1alpha1().ModelRoutes("team-a").List(t.Context(), metav1.ListOptions{})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("stored model routes = %d, err = %v", len(list.Items), err)
	}

	if list.Items[0].Spec.Authentication == nil || list.Items[0].Spec.Authentication.Mode != gatewayv1alpha1.ClientAuthModeRequired {
		t.Errorf("stored Authentication = %+v, want Required", list.Items[0].Spec.Authentication)
	}

	grants := list.Items[0].Spec.Authentication.Grants
	if len(grants) != 1 || grants[0].ConsumerName != "client-a" || len(grants[0].Models) != 1 || grants[0].Models[0] != "coding" {
		t.Fatalf("stored route grants = %+v", grants)
	}

	// 验证 gRPC CreateConsumerKey 拦截缺少调用方引用的请求。
	_, grpcServer, _ := newTestServers()
	grpcClient := adminv1.NewConsumerKeyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err = grpcClient.CreateConsumerKey(t.Context(), &adminv1.CreateConsumerKeyRequest{
		Namespace: "team-a",
		ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateConsumerKey(missing consumer) code = %v, want InvalidArgument", status.Code(err))
	}

	_, err = grpcClient.CreateConsumerKey(t.Context(), &adminv1.CreateConsumerKeyRequest{
		Namespace:    "team-a",
		ConsumerName: "team-b/client-a",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateConsumerKey(cross namespace name) code = %v, want InvalidArgument", status.Code(err))
	}
}

func TestModelRouteGrantsRequireExplicitAuthenticationMode(t *testing.T) {
	httpServer, _, _ := newTestServers()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/v1/namespaces/team-a/model-routes",
		strings.NewReader(`{
			"authentication":{"grants":[{"consumerName":"client-a"}]},
			"parentRefs":[{"name":"edge"}],
			"rules":[{"backendRefs":[{"name":"deepseek"}]}]
		}`))
	req.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("create model route without authentication mode = %d, %s", response.Code, response.Body.String())
	}
}

func TestConsumerKeyCannotBeIssuedToTerminatingConsumer(t *testing.T) {
	_, grpcServer, client := newTestServers()
	now := metav1.Now()
	_, err := client.GatewayV1alpha1().Consumers("team-a").Create(t.Context(), &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Name: "terminating-client", UID: "terminating-uid", DeletionTimestamp: &now},
		Spec:       gatewayv1alpha1.ConsumerSpec{DisplayName: "正在删除的调用方"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create terminating consumer: %v", err)
	}

	grpcClient := adminv1.NewConsumerKeyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err = grpcClient.CreateConsumerKey(t.Context(), &adminv1.CreateConsumerKeyRequest{
		Namespace:    "team-a",
		ConsumerName: "terminating-client",
	})
	if status.Code(err) != codes.NotFound {
		t.Errorf("CreateConsumerKey(terminating owner) code = %v, want NotFound", status.Code(err))
	}
}

func TestConsumerKeyGRPCRejectsInvalidTimestamp(t *testing.T) {
	_, grpcServer, apiClient := newTestServers()
	conn := connectTestGRPCServer(t, grpcServer)
	client := adminv1.NewConsumerKeyServiceClient(conn)
	expires := &timestamppb.Timestamp{Seconds: 1, Nanos: 1_000_000_000}

	_, err := client.CreateConsumerKey(t.Context(), &adminv1.CreateConsumerKeyRequest{
		Namespace: "team-a", DisplayName: "key", ConsumerName: "consumer", ExpiresAt: expires,
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateConsumerKey(invalid expiration) error = %v, want InvalidArgument", err)
	}

	_, err = client.UpdateConsumerKey(t.Context(), &adminv1.UpdateConsumerKeyRequest{
		Namespace: "team-a", Name: "key", Version: "1", DisplayName: "key", ExpiresAt: expires,
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("UpdateConsumerKey(invalid expiration) error = %v, want InvalidArgument", err)
	}

	if got := apiClient.Actions(); len(got) != 0 {
		t.Errorf("invalid timestamp caused API actions: %v", got)
	}
}
