package modelroute

import (
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/registry/generic"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
)

type restOptionsGetterFunc func(
	resource schema.GroupResource,
	obj runtime.Object,
) (generic.RESTOptions, error)

func TestNewRESTReturnsOptionsError(t *testing.T) {
	wantErr := errors.New("options unavailable")
	wantResource := gatewayapi.Resource("modelroutes")
	optionsGetter := restOptionsGetterFunc(func(
		resource schema.GroupResource,
		obj runtime.Object,
	) (generic.RESTOptions, error) {
		if resource != wantResource {
			t.Errorf("NewREST() resource = %v, want %v", resource, wantResource)
		}

		if _, ok := obj.(*gatewayapi.ModelRoute); !ok {
			t.Errorf("NewREST() object = %T, want *gateway.ModelRoute", obj)
		}

		return generic.RESTOptions{}, wantErr
	})

	mainREST, statusREST, err := NewREST(runtime.NewScheme(), optionsGetter)
	if !errors.Is(err, wantErr) {
		t.Errorf("NewREST() error = %v, want errors.Is(error, %v)", err, wantErr)
	}

	if mainREST != nil || statusREST != nil {
		t.Errorf("NewREST() = (%v, %v), want (nil, nil)", mainREST, statusREST)
	}
}

func (f restOptionsGetterFunc) GetRESTOptions(
	resource schema.GroupResource,
	obj runtime.Object,
) (generic.RESTOptions, error) {
	return f(resource, obj)
}
