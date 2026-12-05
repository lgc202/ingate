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
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestConsumerKeyHTTPAndGRPCLifecycle(t *testing.T) {
	httpServer, grpcServer, client := newTestServers()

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
		strings.NewReader(`{"displayName":"研发测试密钥","allowedModels":["deepseek-chat"],"expiresAt":"`+expiresAt+`"}`),
	)
	createReq.Header.Set("Content-Type", "application/json")
	createResp := httptest.NewRecorder()
	httpServer.ServeHTTP(createResp, createReq)
	if createResp.Code != http.StatusOK {
		t.Fatalf("POST /consumer-keys status = %d, body = %s, want 200", createResp.Code, createResp.Body.String())
	}

	var createdPayload struct {
		ConsumerKey struct {
			Namespace     string   `json:"namespace"`
			Name          string   `json:"name"`
			DisplayName   string   `json:"displayName"`
			KeyPrefix     string   `json:"keyPrefix"`
			Disabled      bool     `json:"disabled"`
			AllowedModels []string `json:"allowedModels"`
			ExpiresAt     string   `json:"expiresAt"`
			Version       string   `json:"version"`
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

	listReq := httptest.NewRequest(http.MethodGet, "/api/admin/v1/namespaces/team-a/consumer-keys", nil)
	listResp := httptest.NewRecorder()
	httpServer.ServeHTTP(listResp, listReq)
	if listResp.Code != http.StatusOK {
		t.Fatalf("GET /consumer-keys status = %d, body = %s", listResp.Code, listResp.Body.String())
	}

	if strings.Contains(listResp.Body.String(), createdPayload.PlaintextKey) || strings.Contains(listResp.Body.String(), wantHash) {
		t.Fatalf("LIST response leaked secret or hash: %s", listResp.Body.String())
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
		Namespace:     "team-a",
		Name:          createdPayload.ConsumerKey.Name,
		Version:       createdPayload.ConsumerKey.Version,
		DisplayName:   "研发测试密钥-停用",
		Disabled:      true,
		AllowedModels: []string{"deepseek-chat", "gpt-4o"},
		ExpiresAt:     nil,
	})
	if err != nil {
		t.Fatalf("UpdateConsumerKey() error = %v, want nil", err)
	}

	if !updatedReply.GetConsumerKey().GetDisabled() || updatedReply.GetConsumerKey().GetExpiresAt() != nil || len(updatedReply.GetConsumerKey().GetAllowedModels()) != 2 {
		t.Fatalf("UpdateConsumerKey() = %+v, want disabled=true, expiresAt=nil, 2 models", updatedReply.GetConsumerKey())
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
			"authentication":{"mode":"CLIENT_AUTH_MODE_REQUIRED"},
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

	// 验证 gRPC CreateConsumerKey 校验拦截空白 allowedModels。
	_, grpcServer, _ := newTestServers()
	grpcClient := adminv1.NewConsumerKeyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err = grpcClient.CreateConsumerKey(t.Context(), &adminv1.CreateConsumerKeyRequest{
		Namespace:     "team-a",
		AllowedModels: []string{""},
		ExpiresAt:     timestamppb.New(time.Now().Add(time.Hour)),
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateConsumerKey(empty model entry) code = %v, want InvalidArgument", status.Code(err))
	}
}
