package server_test

import (
	"context"
	"encoding/json"
	"errors"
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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	corefake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	clienttesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	credentialservice "github.com/lgc202/ingate/internal/adminapi/service/credential"
)

func TestCredentialCreateHTTPReturnsOnlySavedMetadata(t *testing.T) {
	httpServer, _, core, _ := credentialTestServers(allowCredentialRequest)
	createdAt := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	core.PrependReactor("create", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		secret := action.(clienttesting.CreateAction).GetObject().(*corev1.Secret).DeepCopy()
		if action.GetNamespace() != "team-a" || secret.Type != corev1.SecretTypeOpaque || string(secret.Data["apiKey"]) != "sk-client" || secret.Labels[repository.CredentialTypeLabel] != repository.CredentialTypeAPIKey {
			t.Error("CreateCredential did not construct the expected managed Opaque Secret")
		}

		secret.ResourceVersion = "7"
		secret.CreationTimestamp = metav1.NewTime(createdAt)

		return true, secret, nil
	})

	var names []string
	for range 2 {
		response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/credentials", `{"displayName":"模型密钥","apiKey":"sk-client"}`)
		requireHTTPStatus(t, response, http.StatusOK)
		if strings.Contains(response.Body.String(), "sk-client") || strings.Contains(response.Body.String(), "apiKey") {
			t.Error("CreateCredential returned sensitive fields")
		}

		var reply adminv1.CreateCredentialReply
		decodeReply(t, response, &reply)
		credential := reply.GetCredential()
		if !strings.HasPrefix(credential.GetName(), "credential-") || credential.GetDisplayName() != "模型密钥" || credential.GetVersion() != "7" || !credential.GetCreateTime().AsTime().Equal(createdAt) {
			t.Errorf("CreateCredential metadata = %v, want generated name and saved metadata", credential)
		}

		names = append(names, credential.GetName())
	}

	if names[0] == names[1] {
		t.Error("duplicate display names did not receive distinct stable names")
	}

	core.PrependReactor("create", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("private-credential")
	})
	failed := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/credentials", `{"apiKey":"sk-client"}`)
	requireHTTPStatus(t, failed, http.StatusInternalServerError)
	if strings.Contains(failed.Body.String(), "private-credential") || strings.Contains(failed.Body.String(), "sk-client") {
		t.Error("credential error response exposed a sensitive value")
	}
}

func TestCredentialHTTPMetadataQueryAndOptionalRotation(t *testing.T) {
	httpServer, _, core, meta := credentialTestServers(allowCredentialRequest)
	meta.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, credentialServerMetadata(), nil
	})
	meta.PrependReactor("list", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		other := credentialServerMetadata()
		other.Name = "foreign"
		other.Labels = nil

		return true, &metav1.List{
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []runtime.RawExtension{{Object: credentialServerMetadata()}, {Object: other}},
		}, nil
	})

	get := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/credentials/key", "")
	requireHTTPStatus(t, get, http.StatusOK)

	list := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/credentials?page_size=5&page_token=before", "")
	requireHTTPStatus(t, list, http.StatusOK)
	var page adminv1.ListCredentialsReply
	decodeReply(t, list, &page)
	if len(page.GetCredentials()) != 1 || page.GetCredentials()[0].GetName() != "key" || page.GetNextPageToken() != "next" {
		t.Errorf("ListCredentials() = %v, want one managed credential and next cursor", &page)
	}

	patches := 0
	meta.PrependReactor("patch", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		patches++
		var patch corev1.Secret
		if err := json.Unmarshal(action.(clienttesting.PatchAction).GetPatch(), &patch); err != nil {
			t.Errorf("decode credential patch: %v", err)
			return true, nil, err
		}

		if (patch.Data != nil) != (patches == 2) {
			t.Error("UpdateCredential did not preserve optional key presence")
		}

		if patches == 2 && string(patch.Data["apiKey"]) != "sk-rotated" {
			t.Error("UpdateCredential did not carry the explicit replacement key")
		}

		updated := credentialServerMetadata()
		updated.ResourceVersion = "8"

		return true, updated, nil
	})

	for _, body := range []string{
		`{"version":"7","displayName":"新名称"}`,
		`{"version":"7","displayName":"新名称","apiKey":"sk-rotated"}`,
	} {
		response := requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/credentials/key", body)
		requireHTTPStatus(t, response, http.StatusOK)
		if strings.Contains(response.Body.String(), "sk-rotated") {
			t.Error("UpdateCredential returned the replacement key")
		}
	}

	if patches != 2 || len(core.Actions()) != 0 {
		t.Errorf("credential metadata operations caused %d patches and %d full Secret calls, want 2 and 0", patches, len(core.Actions()))
	}

	stale := requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/credentials/key", `{"version":"stale"}`)
	requireHTTPStatus(t, stale, http.StatusConflict)

	meta.PrependReactor("delete", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) { return true, nil, nil })
	deleted := requestResource(httpServer, http.MethodDelete, "/api/admin/v1/namespaces/team-a/credentials/key", "")
	requireHTTPStatus(t, deleted, http.StatusOK)
}

func TestCredentialHTTPAndGRPCValidateBeforeStorage(t *testing.T) {
	httpServer, grpcServer, core, meta := credentialTestServers(allowCredentialRequest)
	for _, body := range []string{`{}`, `{"apiKey":"invalid key"}`, `{"apiKey":"key\n"}`} {
		response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/credentials", body)
		requireHTTPStatus(t, response, http.StatusBadRequest)
	}

	invalidUpdate := requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/credentials/key", `{"version":"7","apiKey":""}`)
	requireHTTPStatus(t, invalidUpdate, http.StatusBadRequest)
	invalidNamespace := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/Bad_NS/credentials", `{"apiKey":"sk-client"}`)
	requireHTTPStatus(t, invalidNamespace, http.StatusBadRequest)
	client := adminv1.NewCredentialServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err := client.CreateCredential(t.Context(), &adminv1.CreateCredentialRequest{Namespace: "team-a", ApiKey: "invalid key"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateCredential(invalid gRPC) error = %v, want InvalidArgument", err)
	}

	if len(core.Actions()) != 0 || len(meta.Actions()) != 0 {
		t.Error("invalid credential request reached storage")
	}

	core.PrependReactor("create", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		secret := action.(clienttesting.CreateAction).GetObject().(*corev1.Secret).DeepCopy()
		secret.ResourceVersion = "9"

		return true, secret, nil
	})

	reply, err := client.CreateCredential(t.Context(), &adminv1.CreateCredentialRequest{Namespace: "team-a", ApiKey: "sk-grpc"})
	if err != nil || reply.GetCredential().GetVersion() != "9" {
		t.Errorf("CreateCredential(valid gRPC) = (%v, %v), want saved metadata", reply, err)
	}
}

func TestCredentialRequestsRequireAuthentication(t *testing.T) {
	deny := func(kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(context.Context, any) (any, error) {
			return nil, kratoserrors.Unauthorized("UNAUTHENTICATED", "需要登录")
		}
	}
	httpServer, grpcServer, core, meta := credentialTestServers(deny)
	response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/credentials", `{}`)
	requireHTTPStatus(t, response, http.StatusUnauthorized)
	client := adminv1.NewCredentialServiceClient(connectTestGRPCServer(t, grpcServer))
	_, err := client.GetCredential(t.Context(), &adminv1.GetCredentialRequest{Namespace: "team-a", Name: "key"})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("GetCredential(unauthenticated gRPC) error = %v, want Unauthenticated", err)
	}

	if len(core.Actions()) != 0 || len(meta.Actions()) != 0 {
		t.Error("unauthenticated credential request reached storage")
	}
}

func credentialTestServers(authentication kratosmiddleware.Middleware) (
	*kratoshttp.Server,
	*kratosgrpc.Server,
	*corefake.Clientset,
	*metadatafake.FakeMetadataClient,
) {
	core := corefake.NewClientset()
	meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
	credentials := repository.NewCredential(core.CoreV1(), meta)
	handler := handler.NewCredential(credentialservice.New(credentials))
	httpServer, grpcServer, _ := newTestServersWithCredential(authentication, nil, handler)

	return httpServer, grpcServer, core, meta
}

func allowCredentialRequest(next kratosmiddleware.Handler) kratosmiddleware.Handler {
	return next
}

func credentialServerMetadata() *metav1.PartialObjectMetadata {
	return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
		Namespace:       "team-a",
		Name:            "key",
		UID:             "instance",
		ResourceVersion: "7",
		Labels:          map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
		Annotations:     map[string]string{repository.CredentialDisplayNameAnnotation: "模型密钥"},
	}}
}
