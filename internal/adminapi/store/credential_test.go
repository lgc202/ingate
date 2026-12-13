package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	corefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/metadata"
	metadatafake "k8s.io/client-go/metadata/fake"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

func TestCredentialListForwardsNativeCursor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		query := req.URL.Query()
		if req.URL.Path != "/api/v1/namespaces/team-a/secrets" || query.Get("limit") != "5" || query.Get("continue") != "previous" || query.Get("labelSelector") != CredentialTypeLabel+"="+types.CredentialTypeAPIKey {
			t.Errorf("List(credential page) URL = %s, want team-a Secrets with limit, continue and managed label", req.URL)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(&metav1.PartialObjectMetadataList{
			TypeMeta: metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadataList"},
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []metav1.PartialObjectMetadata{*credentialMetadata()},
		}); err != nil {
			t.Errorf("encode metadata page: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	meta, err := metadata.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("create credential metadata client: %v", err)
	}

	credentials := NewCredentials(nil, meta)
	page, err := credentials.List(t.Context(), types.CredentialListParams{Namespace: "team-a", PageSize: 5, PageToken: "previous"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "key" || page.NextPageToken != "next" {
		t.Errorf("List(credential page) = (%+v, %v), want key and next cursor", page, err)
	}
}

func TestCredentialMetadataQueriesAreScoped(t *testing.T) {
	meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
	core := corefake.NewClientset()
	owned := credentialMetadata()
	foreign := owned.DeepCopy()
	foreign.Name = "foreign"
	foreign.Labels = nil
	meta.PrependReactor("get", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != owned.Namespace {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, owned.Name)
		}

		if action.(clienttesting.GetAction).GetName() == foreign.Name {
			return true, foreign.DeepCopy(), nil
		}

		return true, owned.DeepCopy(), nil
	})
	meta.PrependReactor("list", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != owned.Namespace {
			t.Error("credential List used the wrong Namespace")
		}

		return true, &metav1.List{
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []runtime.RawExtension{{Object: owned.DeepCopy()}, {Object: foreign.DeepCopy()}},
		}, nil
	})

	credentials := NewCredentials(core.CoreV1(), meta)

	got, err := credentials.Get(t.Context(), "team-a", "key")
	if err != nil || got.DisplayName != "模型密钥" || got.Version != "7" {
		t.Fatalf("Get(owned credential) = (%+v, %v), want saved metadata", got, err)
	}

	for _, target := range []struct{ namespace, name string }{
		{namespace: "team-a", name: "foreign"},
		{namespace: "team-b", name: "key"},
	} {
		if _, err := credentials.Get(t.Context(), target.namespace, target.name); !errors.Is(err, errno.ErrNotFound) {
			t.Errorf("Get(%s/%s) error = %v, want NotFound", target.namespace, target.name, err)
		}
	}

	page, err := credentials.List(t.Context(), types.CredentialListParams{Namespace: "team-a", PageSize: 5, PageToken: "previous"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "key" || page.NextPageToken != "next" {
		t.Errorf("List(managed credentials) = (%+v, %v), want one managed item and continue token", page, err)
	}

	if len(core.Actions()) != 0 {
		t.Error("metadata queries invoked the full Secret client")
	}
}

func TestCredentialPatchPreservesOrReplacesKey(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replace), func(t *testing.T) {
			meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
			meta.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
				return true, credentialMetadata(), nil
			})
			patches := 0
			meta.PrependReactor("patch", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
				patches++
				patch := action.(clienttesting.PatchAction)
				var secret corev1.Secret
				if err := json.Unmarshal(patch.GetPatch(), &secret); err != nil {
					t.Errorf("decode credential patch: %v", err)

					return true, nil, err
				}

				if action.GetNamespace() != "team-a" || patch.GetPatchType() != k8stypes.MergePatchType || secret.ResourceVersion != "7" || secret.Annotations[CredentialDisplayNameAnnotation] != "新名称" {
					t.Error("credential patch omitted its Namespace, version or display name")
				}

				if (secret.Data != nil) != replace {
					t.Error("credential patch did not preserve API Key presence")
				}

				if replace && string(secret.Data["apiKey"]) != "sk-replacement" {
					t.Error("credential patch did not carry the replacement key")
				}

				updated := credentialMetadata()
				updated.ResourceVersion = "8"

				return true, updated, nil
			})

			credentials := NewCredentials(nil, meta)
			write := CredentialWrite{
				Namespace:   "team-a",
				Name:        "key",
				Version:     "7",
				DisplayName: "新名称",
			}
			if replace {
				write.Type = types.CredentialTypeAPIKey
				write.APIKey = "sk-replacement"
			}

			updated, err := credentials.Update(t.Context(), write)
			if err != nil || updated.Version != "8" || patches != 1 {
				t.Errorf("Update(credential) = (%+v, %v), patches %d, want version 8 and one patch", updated, err, patches)
			}

			write.Version = "stale"
			if _, err := credentials.Update(t.Context(), write); !errors.Is(err, errno.ErrConflict) || patches != 1 {
				t.Errorf("Update(stale credential) error = %v, patches %d, want conflict without another patch", err, patches)
			}
		})
	}
}

func TestCredentialDeleteGuardsInstanceAndOwnership(t *testing.T) {
	meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
	owned := true
	meta.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		object := credentialMetadata()
		if !owned {
			object.Labels = nil
		}

		return true, object, nil
	})
	deletes := 0
	meta.PrependReactor("delete", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		deletes++
		options := action.(clienttesting.DeleteAction).GetDeleteOptions()
		if options.Preconditions == nil || options.Preconditions.UID == nil || options.Preconditions.ResourceVersion == nil || *options.Preconditions.UID != "instance" || *options.Preconditions.ResourceVersion != "7" {
			t.Error("Delete(credential) omitted UID or resourceVersion preconditions")
		}

		return true, nil, nil
	})

	credentials := NewCredentials(nil, meta)
	if err := credentials.Delete(t.Context(), "team-a", "key"); err != nil {
		t.Fatalf("Delete(owned credential): %v", err)
	}

	owned = false
	if err := credentials.Delete(t.Context(), "team-a", "key"); !errors.Is(err, errno.ErrNotFound) || deletes != 1 {
		t.Errorf("Delete(foreign Secret) error = %v, deletes %d, want NotFound and one earlier delete", err, deletes)
	}
}

func TestCredentialErrorsHideTextAndRetainCauses(t *testing.T) {
	for _, cause := range []error{
		apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, "key", errors.New("private-credential")),
		apierrors.NewBadRequest("private-credential"),
		apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "private-credential"),
		errors.New("private-credential"),
		context.Canceled,
	} {
		err := translateCredentialError(cause)
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "private-credential") {
			t.Errorf("credential error did not preserve its cause with a redacted message for %T", cause)
		}
	}

	if err := translateCredentialError(apierrors.NewBadRequest("sensitive")); !errors.Is(err, errno.ErrInvalid) {
		t.Errorf("bad credential request classification = %v, want Invalid", err)
	}

	if err := translateCredentialError(apierrors.NewConflict(schema.GroupResource{Resource: "secrets"}, "key", nil)); !errors.Is(err, errno.ErrConflict) {
		t.Errorf("credential conflict classification = %v, want Conflict", err)
	}
}

func TestCredentialReadAPIKeyRequiresManagedLabel(t *testing.T) {
	core := corefake.NewSimpleClientset(
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a",
				Name:      "managed",
				Labels:    map[string]string{CredentialTypeLabel: types.CredentialTypeAPIKey},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{"apiKey": []byte("sk-valid")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "foreign"},
			Data:       map[string][]byte{"apiKey": []byte("sk-foreign")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a",
				Name:      "empty",
				Labels:    map[string]string{CredentialTypeLabel: types.CredentialTypeAPIKey},
			},
		},
	)
	credentials := NewCredentials(core.CoreV1(), nil)

	got, err := credentials.ReadAPIKey(t.Context(), "team-a", "managed")
	if err != nil || got != "sk-valid" {
		t.Fatalf("ReadAPIKey(managed) = (%q, %v), want (sk-valid, nil)", got, err)
	}

	if _, err := credentials.ReadAPIKey(t.Context(), "team-a", "foreign"); !errors.Is(err, errno.ErrNotFound) {
		t.Errorf("ReadAPIKey(foreign) error = %v, want errno.ErrNotFound", err)
	}

	if _, err := credentials.ReadAPIKey(t.Context(), "team-a", "empty"); !errors.Is(err, errno.ErrInvalid) {
		t.Errorf("ReadAPIKey(empty) error = %v, want errno.ErrInvalid", err)
	}
}

func credentialMetadata() *metav1.PartialObjectMetadata {
	return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
		Namespace:       "team-a",
		Name:            "key",
		UID:             "instance",
		ResourceVersion: "7",
		Labels:          map[string]string{CredentialTypeLabel: types.CredentialTypeAPIKey},
		Annotations:     map[string]string{CredentialDisplayNameAnnotation: "模型密钥"},
	}}
}
