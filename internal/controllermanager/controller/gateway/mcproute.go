package gateway

import (
	"context"
	"fmt"
	"path"
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func (c *aiCompilation) compileMCPRoutes(routes []*mcpRoute) error {
	ordered := slices.Clone(routes)
	slices.SortFunc(ordered, func(a, b *mcpRoute) int {
		return compareMeta(a.ObjectMeta, b.ObjectMeta)
	})

	for _, route := range ordered {
		if !route.DeletionTimestamp.IsZero() {
			continue
		}

		listeners := c.matchingListeners(route.Namespace, route.parents)
		if len(listeners) == 0 {
			continue
		}

		if len(route.refs) == 0 || len(route.refs) > 16 {
			return fmt.Errorf("MCPRoute %q requires 1 to 16 MCPBackend references", path.Join(route.Namespace, route.Name))
		}

		entryPath := route.match.Path
		for _, listener := range listeners {
			if len(c.modelRoutes[listener]) != 0 && (entryPath == aidataplane.ModelChatCompletionsPath || entryPath == aidataplane.ModelResponsesPath) {
				return fmt.Errorf("MCPRoute %q path %q conflicts with model operations on listener %q", path.Join(route.Namespace, route.Name), entryPath, listener.listenerName)
			}
		}

		compiled := route.match
		compiled.Targets = make([]aidataplane.MCPRouteTarget, len(route.refs))
		for i, ref := range route.refs {
			key := client.ObjectKey{Namespace: route.Namespace, Name: ref.Name}
			binding := c.mcpBackends[key]
			if binding == nil || binding.network == nil || binding.backend.securityPolicy.policyInvalid {
				continue
			}

			compiled.Targets[i] = aidataplane.MCPRouteTarget{
				BackendName: c.bindNetworkBackend(binding.backend.networkKey),
				BackendPath: binding.backend.path,
			}
		}

		for _, listener := range listeners {
			c.mcpRoutes[listener] = append(c.mcpRoutes[listener], compiled)
		}
	}

	return nil
}

func (r *Reconciler) updateMCPRouteStatuses(ctx context.Context, routes []*mcpRoute, statuses []backendStatus) error {
	backends := make(map[client.ObjectKey]metav1.Condition, len(statuses))
	for _, status := range statuses {
		backends[status.key] = status.condition
	}

	for _, compiled := range routes {
		if !compiled.DeletionTimestamp.IsZero() {
			continue
		}

		key := client.ObjectKey{Namespace: compiled.Namespace, Name: compiled.Name}
		var route gatewayv1alpha1.MCPRoute
		if err := r.client.Get(ctx, key, &route); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("get MCPRoute %q for status: %w", key, err)
		}

		if route.UID != compiled.UID || route.Generation != compiled.Generation || !route.DeletionTimestamp.IsZero() {
			continue
		}

		desired := mcpRouteParentStatuses(&route, resolvedMCPRouteRefs(compiled, backends))
		if apiequality.Semantic.DeepEqual(route.Status.Parents, desired) {
			continue
		}

		route.Status.Parents = desired
		if err := r.client.Status().Update(ctx, &route); err != nil {
			return fmt.Errorf("update MCPRoute %q status: %w", key, err)
		}
	}

	return nil
}

func resolvedMCPRouteRefs(route *mcpRoute, backends map[client.ObjectKey]metav1.Condition) metav1.Condition {
	resolved := metav1.Condition{
		Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: route.Generation,
		Reason: "ResolvedRefs", Message: "all MCPBackend references resolve to usable resources",
	}
	for _, ref := range route.refs {
		condition, ok := backends[client.ObjectKey{Namespace: route.Namespace, Name: ref.Name}]
		if !ok {
			resolved.Status = metav1.ConditionFalse
			resolved.Reason = "MCPBackendNotFound"
			resolved.Message = fmt.Sprintf("MCPBackend %q does not exist or is being deleted", ref.Name)

			return resolved
		}

		if condition.Status != metav1.ConditionTrue {
			resolved.Status = metav1.ConditionFalse
			resolved.Reason = condition.Reason
			resolved.Message = fmt.Sprintf("MCPBackend %q: %s", ref.Name, condition.Message)

			return resolved
		}
	}

	return resolved
}

func mcpRouteParentStatuses(route *gatewayv1alpha1.MCPRoute, resolved metav1.Condition) []gatewayv1alpha1.RouteParentStatus {
	var desired []gatewayv1alpha1.RouteParentStatus
	for _, ref := range route.Spec.ParentRefs {
		parent := gatewayv1alpha1.RouteParentStatus{ParentRef: ref, ControllerName: controllerName}
		for _, previous := range route.Status.Parents {
			if previous.ParentRef == ref && previous.ControllerName == controllerName {
				parent.Conditions = slices.Clone(previous.Conditions)
				break
			}
		}

		meta.SetStatusCondition(&parent.Conditions, resolved)
		desired = append(desired, parent)
	}

	for _, parent := range route.Status.Parents {
		if parent.ControllerName != controllerName {
			desired = append(desired, parent)
		}
	}

	return desired
}
