package gateway

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/go-cmp/cmp"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/apiserver/pkg/storage/storagebackend/factory"
	"k8s.io/client-go/tools/cache"
)

type registryOptions struct {
	failResource string
	failure      error
	attrs        map[string]storage.AttrFunc
	destroyed    []string
}

func TestNewStorageUsesMetadataSelectorsAndIsolatesStatus(t *testing.T) {
	options := &registryOptions{attrs: make(map[string]storage.AttrFunc)}
	stores, err := NewStorage(runtime.NewScheme(), options)
	if err != nil {
		t.Fatalf("NewStorage() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		for _, store := range stores {
			store.Destroy()
		}
	})
	for _, name := range []string{"gateways", "backends", "httproutes", "aibackends", "modelroutes", "mcproutes", "mcpbackends", "consumers", "consumerkeys"} {
		t.Run(name, func(t *testing.T) {
			main := stores[name]
			if main == nil || options.attrs[name] == nil {
				t.Fatalf("storage %s missing main resource or selector attributes", name)
			}

			obj := main.New()
			metadata, err := meta.Accessor(obj)
			if err != nil {
				t.Fatalf("%s object metadata: %v", name, err)
			}

			metadata.SetName("edge")
			metadata.SetNamespace("team-a")
			metadata.SetLabels(map[string]string{"env": "production"})
			predicate := storage.SelectionPredicate{
				Label:    labels.SelectorFromSet(labels.Set{"env": "production"}),
				Field:    fields.OneTermEqualSelector("metadata.namespace", "team-a"),
				GetAttrs: options.attrs[name],
			}
			matches, err := predicate.Matches(obj)
			if err != nil || !matches {
				t.Errorf("%s metadata selector = %t, %v, want true, nil", name, matches, err)
			}

			metadata.SetNamespace("team-b")
			matches, err = predicate.Matches(obj)
			if err != nil || matches {
				t.Errorf("%s metadata selector for other namespace = %t, %v, want false, nil", name, matches, err)
			}

			status := stores[name+"/status"]
			if name == "consumers" || name == "consumerkeys" {
				if status != nil {
					t.Errorf("%s unexpectedly has a status subresource", name)
				}

				return
			}

			if status == nil {
				t.Fatalf("missing status storage for %s", name)
			}

			if got, want := reflect.TypeOf(status.New()), reflect.TypeOf(obj); got != want {
				t.Errorf("%s/status.New() type = %v, want %v", name, got, want)
			}

			if _, ok := status.(rest.Patcher); !ok {
				t.Errorf("%s/status does not support Patch", name)
			}

			assertStatusOperations(t, status)
			status.Destroy()
			if len(options.destroyed) != 0 {
				t.Errorf("%s/status.Destroy() destroyed shared storage: %v", name, options.destroyed)
			}
		})
	}
}

func TestNewStorageDestroysOpenedStoresOnFailure(t *testing.T) {
	failure := errors.New("storage setup failed")
	options := &registryOptions{
		failResource: "consumers",
		failure:      failure,
		attrs:        make(map[string]storage.AttrFunc),
	}

	got, err := NewStorage(runtime.NewScheme(), options)
	if !errors.Is(err, failure) || got != nil {
		t.Errorf("NewStorage(consumers failure) = %v, %v, want nil and wrapped setup failure", got, err)
	}

	want := []string{"consumerkeys", "mcpbackends", "mcproutes", "modelroutes", "aibackends", "backends", "httproutes", "gateways"}
	if diff := cmp.Diff(want, options.destroyed); diff != "" {
		t.Errorf("Destroy order mismatch (-want +got):\n%s", diff)
	}
}

func (o *registryOptions) GetRESTOptions(
	resource schema.GroupResource,
	_ runtime.Object,
) (generic.RESTOptions, error) {
	if resource.Resource == o.failResource {
		return generic.RESTOptions{}, o.failure
	}

	return generic.RESTOptions{
		ResourcePrefix: resource.Resource,
		StorageConfig:  &storagebackend.ConfigForResource{},
		Decorator: func(
			_ *storagebackend.ConfigForResource,
			_ string,
			_ func(runtime.Object) (string, error),
			_, _ func() runtime.Object,
			attrs storage.AttrFunc,
			_ storage.IndexerFuncs,
			_ *cache.Indexers,
		) (storage.Interface, factory.DestroyFunc, error) {
			o.attrs[resource.Resource] = attrs

			return nil, func() { o.destroyed = append(o.destroyed, resource.Resource) }, nil
		},
	}, nil
}

func assertStatusOperations(t *testing.T, status rest.Storage) {
	t.Helper()

	if _, ok := status.(rest.Creater); ok {
		t.Error("status storage implements rest.Creater")
	}

	if _, ok := status.(rest.Lister); ok {
		t.Error("status storage implements rest.Lister")
	}

	if _, ok := status.(rest.GracefulDeleter); ok {
		t.Error("status storage implements rest.GracefulDeleter")
	}

	if _, ok := status.(rest.Watcher); ok {
		t.Error("status storage implements rest.Watcher")
	}
}
