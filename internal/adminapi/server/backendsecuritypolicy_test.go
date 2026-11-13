package server_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const policySpecJSON = `{
	"targetRefs": [
		{"group":"gateway.ingate.io","kind":"AIBackend","name":"model-a"},
		{"group":"gateway.ingate.io","kind":"AIBackend","name":"model-b"}
	],
	"type": "APIKey",
	"apiKey": {"secretRef":{"name":"credential"}}
}`

func TestBackendSecurityPolicyHTTPCRUD(t *testing.T) {
	httpServer, _, client := newTestServers()
	createdAt := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	var created *gatewayv1alpha1.BackendSecurityPolicy
	client.PrependReactor("create", "backendsecuritypolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		created = action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.BackendSecurityPolicy).DeepCopy()
		if len(created.Spec.TargetRefs) != 2 ||
			created.Spec.TargetRefs[0].Group != gatewayv1alpha1.GroupName ||
			created.Spec.TargetRefs[0].Kind != "AIBackend" ||
			created.Spec.TargetRefs[0].Name != "model-a" || created.Spec.TargetRefs[1].Name != "model-b" ||
			created.Spec.Type != gatewayv1alpha1.BackendSecurityPolicyTypeAPIKey {
			t.Error("CreateBackendSecurityPolicy() did not preserve native target references and authentication type")
		}

		created.ResourceVersion = "7"
		created.Generation = 1
		created.CreationTimestamp = metav1.NewTime(createdAt)

		return true, created.DeepCopy(), nil
	})

	response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/backend-security-policies", `{"spec":`+policySpecJSON+`}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var createReply adminv1.CreateBackendSecurityPolicyReply
	decodeReply(t, response, &createReply)
	policy := createReply.GetPolicy()
	if !strings.HasPrefix(policy.GetName(), "backendsecuritypolicy-") ||
		policy.GetNamespace() != "team-a" || policy.GetVersion() != "7" ||
		!policy.GetCreateTime().AsTime().Equal(createdAt) {
		t.Errorf("CreateBackendSecurityPolicy() = %v, want generated identity and saved metadata", policy)
	}

	if len(policy.GetSpec().GetTargetRefs()) != 2 || policy.GetSpec().GetApiKey().GetSecretRef().GetName() != "credential" {
		t.Errorf("CreateBackendSecurityPolicy() Spec = %v, want two models sharing credential", policy.GetSpec())
	}

	if policy.GetGeneration() != 1 || len(policy.GetConditions()) != 0 {
		t.Errorf("CreateBackendSecurityPolicy() state = %v, want generation 1 awaiting observation", policy)
	}

	if created == nil {
		t.Fatal("CreateBackendSecurityPolicy() did not reach the native client")
	}

	// 模拟 Controller 在创建后记录观测结果，再由管理接口读取和更新配置。
	created.ResourceVersion = "8"
	created.Annotations = map[string]string{"owner": "retained"}
	created.Status.Conditions = []metav1.Condition{{
		Type:               "Accepted",
		Status:             metav1.ConditionFalse,
		ObservedGeneration: 1,
		LastTransitionTime: metav1.NewTime(createdAt),
		Reason:             "Conflicted",
		Message:            "multiple policies",
	}}
	if err := client.Tracker().Add(created); err != nil {
		t.Fatalf("store created policy in fake client: %v", err)
	}

	path := "/api/admin/v1/namespaces/team-a/backend-security-policies/" + policy.GetName()
	get := requestResource(httpServer, http.MethodGet, path, "")
	requireHTTPStatus(t, get, http.StatusOK)
	var getReply adminv1.GetBackendSecurityPolicyReply
	decodeReply(t, get, &getReply)
	if len(getReply.GetPolicy().GetConditions()) != 1 || getReply.GetPolicy().GetConditions()[0].GetReason() != "Conflicted" {
		t.Errorf("GetBackendSecurityPolicy() state = %v, want Controller observation", getReply.GetPolicy())
	}

	wrongNamespace := requestResource(httpServer, http.MethodGet, strings.Replace(path, "team-a", "team-b", 1), "")
	requireHTTPStatus(t, wrongNamespace, http.StatusNotFound)

	client.PrependReactor("list", "backendsecuritypolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		options := action.(clienttesting.ListActionImpl).GetListOptions()
		if action.GetNamespace() != "team-a" || options.Limit != 5 || options.Continue != "previous" {
			t.Errorf("ListBackendSecurityPolicies() options = %+v, Namespace = %q, want requested page", options, action.GetNamespace())
		}

		return true, &gatewayv1alpha1.BackendSecurityPolicyList{
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []gatewayv1alpha1.BackendSecurityPolicy{*created.DeepCopy()},
		}, nil
	})

	list := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/backend-security-policies?page_size=5&page_token=previous", "")
	requireHTTPStatus(t, list, http.StatusOK)
	var listReply adminv1.ListBackendSecurityPoliciesReply
	decodeReply(t, list, &listReply)
	if len(listReply.GetPolicies()) != 1 || listReply.GetPolicies()[0].GetName() != policy.GetName() || listReply.GetNextPageToken() != "next" {
		t.Errorf("ListBackendSecurityPolicies() = %v, want saved policy and next cursor", &listReply)
	}

	client.PrependReactor("update", "backendsecuritypolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		updated := action.(clienttesting.UpdateAction).GetObject().(*gatewayv1alpha1.BackendSecurityPolicy).DeepCopy()
		if updated.Annotations["owner"] != "retained" || len(updated.Status.Conditions) != 1 {
			t.Error("UpdateBackendSecurityPolicy() lost metadata or Controller state")
		}

		updated.ResourceVersion = "9"
		updated.Generation = 2
		if err := client.Tracker().Update(gatewayv1alpha1.SchemeGroupVersion.WithResource("backendsecuritypolicies"), updated, updated.Namespace); err != nil {
			return true, nil, err
		}

		return true, updated, nil
	})
	updatedSpec := strings.Replace(policySpecJSON, `"credential"`, `"replacement"`, 1)
	update := requestResource(httpServer, http.MethodPut, path, `{"version":"8","spec":`+updatedSpec+`}`)
	requireHTTPStatus(t, update, http.StatusOK)
	var updateReply adminv1.UpdateBackendSecurityPolicyReply
	decodeReply(t, update, &updateReply)
	if updateReply.GetPolicy().GetVersion() != "9" || updateReply.GetPolicy().GetSpec().GetApiKey().GetSecretRef().GetName() != "replacement" {
		t.Errorf("UpdateBackendSecurityPolicy() = %v, want saved version and replacement reference", &updateReply)
	}

	if updateReply.GetPolicy().GetGeneration() != 2 || len(updateReply.GetPolicy().GetConditions()) != 1 || updateReply.GetPolicy().GetConditions()[0].GetObservedGeneration() != 1 {
		t.Errorf("UpdateBackendSecurityPolicy() state = %v, want new generation and retained older observation", updateReply.GetPolicy())
	}

	stale := requestResource(httpServer, http.MethodPut, path, `{"version":"8","spec":`+updatedSpec+`}`)
	requireHTTPStatus(t, stale, http.StatusConflict)

	deleted := requestResource(httpServer, http.MethodDelete, path, "")
	requireHTTPStatus(t, deleted, http.StatusOK)

	missing := requestResource(httpServer, http.MethodGet, path, "")
	requireHTTPStatus(t, missing, http.StatusNotFound)
}

func TestBackendSecurityPolicyValidationPrecedesStorage(t *testing.T) {
	httpServer, grpcServer, client := newTestServers()
	for _, body := range []string{
		`{}`,
		`{"spec":{"type":"APIKey"}}`,
		`{"spec":` + strings.Replace(policySpecJSON, `"APIKey"`, `"Other"`, 1) + `}`,
		`{"spec":` + strings.Replace(policySpecJSON, `"AIBackend"`, `"Backend"`, 1) + `}`,
		`{"spec":` + strings.Replace(policySpecJSON, `"credential"`, `""`, 1) + `}`,
	} {
		response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/backend-security-policies", body)
		requireHTTPStatus(t, response, http.StatusBadRequest)
	}

	grpcClient := adminv1.NewBackendSecurityPolicyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err := grpcClient.CreateBackendSecurityPolicy(t.Context(), &adminv1.CreateBackendSecurityPolicyRequest{Namespace: "team-a"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateBackendSecurityPolicy(missing gRPC Spec) error = %v, want InvalidArgument", err)
	}

	if len(client.Actions()) != 0 {
		t.Errorf("invalid policy requests caused %d native API calls, want zero", len(client.Actions()))
	}
}

func TestBackendSecurityPolicyAuthenticationPrecedesStorage(t *testing.T) {
	deny := func(kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(context.Context, any) (any, error) {
			return nil, kratoserrors.Unauthorized("UNAUTHENTICATED", "需要登录")
		}
	}
	httpServer, grpcServer, client := newTestServersWithAuthentication(deny)
	response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/backend-security-policies", `{}`)
	requireHTTPStatus(t, response, http.StatusUnauthorized)
	grpcClient := adminv1.NewBackendSecurityPolicyServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err := grpcClient.GetBackendSecurityPolicy(t.Context(), &adminv1.GetBackendSecurityPolicyRequest{Namespace: "team-a", Name: "policy"})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("GetBackendSecurityPolicy(unauthenticated gRPC) error = %v, want Unauthenticated", err)
	}

	if len(client.Actions()) != 0 {
		t.Errorf("unauthenticated policy requests caused %d native API calls, want zero", len(client.Actions()))
	}
}

func TestBackendSecurityPolicyGRPCResultsAndErrors(t *testing.T) {
	_, grpcServer, client := newTestServers()
	grpcClient := adminv1.NewBackendSecurityPolicyServiceClient(connectTestGRPCServer(t, grpcServer))
	var create adminv1.CreateBackendSecurityPolicyRequest
	if err := protojson.Unmarshal([]byte(`{"namespace":"team-a","spec":`+policySpecJSON+`}`), &create); err != nil {
		t.Fatalf("decode gRPC policy fixture: %v", err)
	}

	reply, err := grpcClient.CreateBackendSecurityPolicy(t.Context(), &create)
	if err != nil || reply.GetPolicy().GetNamespace() != "team-a" || len(reply.GetPolicy().GetSpec().GetTargetRefs()) != 2 {
		t.Fatalf("CreateBackendSecurityPolicy(valid gRPC) = (%v, %v), want saved policy with two targets", reply, err)
	}

	groupResource := gatewayv1alpha1.SchemeGroupVersion.WithResource("backendsecuritypolicies").GroupResource()
	for _, test := range []struct {
		cause   error
		code    codes.Code
		reason  string
		message string
	}{
		{
			cause:   apierrors.NewNotFound(groupResource, "policy"),
			code:    codes.NotFound,
			reason:  "BACKEND_SECURITY_POLICY_NOT_FOUND",
			message: "认证策略不存在",
		},
		{
			cause:   apierrors.NewConflict(groupResource, "policy", nil),
			code:    codes.Aborted,
			reason:  "BACKEND_SECURITY_POLICY_CONFLICT",
			message: "认证策略已被修改，请刷新后重试",
		},
		{
			cause:   errors.New("private-storage-error"),
			code:    codes.Internal,
			reason:  "INTERNAL_SERVER_ERROR",
			message: "服务器内部错误",
		},
	} {
		client.PrependReactor("get", "backendsecuritypolicies", func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, test.cause
		})

		_, err := grpcClient.GetBackendSecurityPolicy(t.Context(), &adminv1.GetBackendSecurityPolicyRequest{Namespace: "team-a", Name: "policy"})
		public := kratoserrors.FromError(err)
		if status.Code(err) != test.code || public.Reason != test.reason || public.Message != test.message {
			t.Errorf("GetBackendSecurityPolicy(storage error) = %v, want code %v, reason %q and message %q", err, test.code, test.reason, test.message)
		}
	}
}
