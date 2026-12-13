package store

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corefake "k8s.io/client-go/kubernetes/fake"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

func TestNamespaceListForwardsNativeCursor(t *testing.T) {
	createdAt := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		query := req.URL.Query()
		if req.URL.Path != "/api/v1/namespaces" || query.Get("limit") != "5" || query.Get("continue") != "previous" {
			t.Errorf("List(namespace page) URL = %s, want /api/v1/namespaces with limit and continue", req.URL)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(&corev1.NamespaceList{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "NamespaceList"},
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items: []corev1.Namespace{{
				ObjectMeta: metav1.ObjectMeta{
					Name:              "dev",
					ResourceVersion:   "7",
					CreationTimestamp: metav1.NewTime(createdAt),
				},
				Status: corev1.NamespaceStatus{Phase: corev1.NamespaceActive},
			}},
		}); err != nil {
			t.Errorf("encode namespace page: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	core, err := coreclient.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("create core client: %v", err)
	}

	namespaces := NewNamespaces(core)
	page, err := namespaces.List(t.Context(), types.CursorParams{PageSize: 5, PageToken: "previous"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "dev" || page.Items[0].Phase != "Active" || page.Items[0].Version != "7" || !page.Items[0].CreateTime.Equal(createdAt) || page.NextPageToken != "next" {
		t.Errorf("List(namespace page) = (%+v, %v), want dev Active version 7 and next cursor", page, err)
	}
}

func TestNamespaceCreateTranslatesErrors(t *testing.T) {
	core := corefake.NewClientset()
	createdAt := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	core.PrependReactor("create", "namespaces", func(action clienttesting.Action) (bool, runtime.Object, error) {
		ns := action.(clienttesting.CreateAction).GetObject().(*corev1.Namespace).DeepCopy()
		switch ns.Name {
		case "existing":
			return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "namespaces"}, ns.Name)
		case "bad":
			return true, nil, apierrors.NewBadRequest("invalid namespace")
		}

		ns.ResourceVersion = "9"
		ns.CreationTimestamp = metav1.NewTime(createdAt)
		ns.Status.Phase = corev1.NamespaceActive

		return true, ns, nil
	})
	namespaces := NewNamespaces(core.CoreV1())

	created, err := namespaces.Create(t.Context(), "staging")
	if err != nil || created.Name != "staging" || created.Phase != "Active" || created.Version != "9" || !created.CreateTime.Equal(createdAt) {
		t.Fatalf("Create(staging) = (%+v, %v), want Active namespace version 9", created, err)
	}

	if _, err := namespaces.Create(t.Context(), "existing"); !errors.Is(err, errno.ErrAlreadyExists) {
		t.Errorf("Create(existing) error = %v, want errno.ErrAlreadyExists", err)
	}

	if _, err := namespaces.Create(t.Context(), "bad"); !errors.Is(err, errno.ErrInvalid) {
		t.Errorf("Create(bad) error = %v, want errno.ErrInvalid", err)
	}
}
