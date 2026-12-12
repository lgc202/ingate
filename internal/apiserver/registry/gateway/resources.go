package gateway

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/generic"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

type gatewayStrategy struct{ mainStrategy }
type gatewayStatusStrategy struct{ statusStrategy }

func (gatewayStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.Gateway)
	o.Status = gatewayapi.GatewayStatus{}
	o.Generation = 1
}

func (gatewayStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.Gateway), old.(*gatewayapi.Gateway)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (gatewayStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGateway(obj.(*gatewayapi.Gateway))
}

func (gatewayStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGatewayUpdate(obj.(*gatewayapi.Gateway), old.(*gatewayapi.Gateway))
}

func (gatewayStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.Gateway), old.(*gatewayapi.Gateway)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (gatewayStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGatewayStatusUpdate(obj.(*gatewayapi.Gateway), old.(*gatewayapi.Gateway))
}

type httpRouteStrategy struct{ mainStrategy }
type httpRouteStatusStrategy struct{ statusStrategy }

func (httpRouteStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.HTTPRoute)
	o.Status = gatewayapi.HTTPRouteStatus{}
	o.Generation = 1
}

func (httpRouteStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.HTTPRoute), old.(*gatewayapi.HTTPRoute)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (httpRouteStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateHTTPRoute(obj.(*gatewayapi.HTTPRoute))
}

func (httpRouteStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateHTTPRouteUpdate(obj.(*gatewayapi.HTTPRoute), old.(*gatewayapi.HTTPRoute))
}

func (httpRouteStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.HTTPRoute), old.(*gatewayapi.HTTPRoute)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (httpRouteStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateHTTPRouteStatusUpdate(obj.(*gatewayapi.HTTPRoute), old.(*gatewayapi.HTTPRoute))
}

type backendStrategy struct{ mainStrategy }
type backendStatusStrategy struct{ statusStrategy }

func (backendStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.Backend)
	sortBackendEndpoints(o.Spec.Endpoints)
	o.Status = gatewayapi.BackendStatus{}
	o.Generation = 1
}

func (backendStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.Backend), old.(*gatewayapi.Backend)
	sortBackendEndpoints(next.Spec.Endpoints)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (backendStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateBackend(obj.(*gatewayapi.Backend))
}

func (backendStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateBackendUpdate(obj.(*gatewayapi.Backend), old.(*gatewayapi.Backend))
}

func (backendStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.Backend), old.(*gatewayapi.Backend)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (backendStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateBackendStatusUpdate(obj.(*gatewayapi.Backend), old.(*gatewayapi.Backend))
}

type aiBackendStrategy struct{ mainStrategy }
type aiBackendStatusStrategy struct{ statusStrategy }

func (aiBackendStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.AIBackend)
	o.Status = gatewayapi.AIBackendStatus{}
	o.Generation = 1
}

func (aiBackendStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.AIBackend), old.(*gatewayapi.AIBackend)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (aiBackendStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateAIBackend(obj.(*gatewayapi.AIBackend))
}

func (aiBackendStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateAIBackendUpdate(obj.(*gatewayapi.AIBackend), old.(*gatewayapi.AIBackend))
}

func (aiBackendStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.AIBackend), old.(*gatewayapi.AIBackend)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (aiBackendStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateAIBackendStatusUpdate(obj.(*gatewayapi.AIBackend), old.(*gatewayapi.AIBackend))
}

type modelRouteStrategy struct{ mainStrategy }
type modelRouteStatusStrategy struct{ statusStrategy }

func (modelRouteStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.ModelRoute)
	o.Status = gatewayapi.ModelRouteStatus{}
	o.Generation = 1
}

func (modelRouteStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.ModelRoute), old.(*gatewayapi.ModelRoute)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (modelRouteStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateModelRoute(obj.(*gatewayapi.ModelRoute))
}

func (modelRouteStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateModelRouteUpdate(obj.(*gatewayapi.ModelRoute), old.(*gatewayapi.ModelRoute))
}

func (modelRouteStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.ModelRoute), old.(*gatewayapi.ModelRoute)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (modelRouteStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateModelRouteStatusUpdate(obj.(*gatewayapi.ModelRoute), old.(*gatewayapi.ModelRoute))
}

type mcpRouteStrategy struct{ mainStrategy }
type mcpRouteStatusStrategy struct{ statusStrategy }

func (mcpRouteStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.MCPRoute)
	o.Status = gatewayapi.MCPRouteStatus{}
	o.Generation = 1
}

func (mcpRouteStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.MCPRoute), old.(*gatewayapi.MCPRoute)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (mcpRouteStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPRoute(obj.(*gatewayapi.MCPRoute))
}

func (mcpRouteStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPRouteUpdate(obj.(*gatewayapi.MCPRoute), old.(*gatewayapi.MCPRoute))
}

func (mcpRouteStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.MCPRoute), old.(*gatewayapi.MCPRoute)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (mcpRouteStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPRouteStatusUpdate(obj.(*gatewayapi.MCPRoute), old.(*gatewayapi.MCPRoute))
}

type mcpBackendStrategy struct{ mainStrategy }
type mcpBackendStatusStrategy struct{ statusStrategy }

func (mcpBackendStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(*gatewayapi.MCPBackend)
	o.Status = gatewayapi.MCPBackendStatus{}
	o.Generation = 1
}

func (mcpBackendStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.MCPBackend), old.(*gatewayapi.MCPBackend)
	next.Status = prev.Status
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (mcpBackendStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPBackend(obj.(*gatewayapi.MCPBackend))
}

func (mcpBackendStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPBackendUpdate(obj.(*gatewayapi.MCPBackend), old.(*gatewayapi.MCPBackend))
}

func (mcpBackendStatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.MCPBackend), old.(*gatewayapi.MCPBackend)
	next.Spec = prev.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &prev.ObjectMeta)
}

func (mcpBackendStatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateMCPBackendStatusUpdate(obj.(*gatewayapi.MCPBackend), old.(*gatewayapi.MCPBackend))
}

type consumerKeyStrategy struct{ baseStrategy }

func (consumerKeyStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	obj.(*gatewayapi.ConsumerKey).Generation = 1
}

func (consumerKeyStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.ConsumerKey), old.(*gatewayapi.ConsumerKey)
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (consumerKeyStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKey(obj.(*gatewayapi.ConsumerKey))
}

func (consumerKeyStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKeyUpdate(obj.(*gatewayapi.ConsumerKey), old.(*gatewayapi.ConsumerKey))
}

type consumerStrategy struct{ baseStrategy }

func (consumerStrategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	obj.(*gatewayapi.Consumer).Generation = 1
}

func (consumerStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(*gatewayapi.Consumer), old.(*gatewayapi.Consumer)
	next.Generation = nextGeneration(prev.Generation, prev.Spec, next.Spec)
}

func (consumerStrategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumer(obj.(*gatewayapi.Consumer))
}

func (consumerStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerUpdate(obj.(*gatewayapi.Consumer), old.(*gatewayapi.Consumer))
}

func sortBackendEndpoints(endpoints []gatewayapi.Endpoint) {
	slices.SortFunc(endpoints, func(a, b gatewayapi.Endpoint) int {
		if order := cmp.Compare(a.Address, b.Address); order != 0 {
			return order
		}

		return cmp.Compare(a.Port, b.Port)
	})
}

func consumerKeyAttrs(obj runtime.Object) (labels.Set, fields.Set, error) {
	key, ok := obj.(*gatewayapi.ConsumerKey)
	if !ok {
		return nil, nil, fmt.Errorf("expected *gateway.ConsumerKey, got %T", obj)
	}

	selectable := generic.ObjectMetaFieldsSet(&key.ObjectMeta, true)
	selectable["spec.consumerName"] = key.Spec.ConsumerName
	if len(key.OwnerReferences) == 1 {
		selectable["metadata.ownerReferences.uid"] = string(key.OwnerReferences[0].UID)
	}

	return labels.Set(key.Labels), selectable, nil
}
