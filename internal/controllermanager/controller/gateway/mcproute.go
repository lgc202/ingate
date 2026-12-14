package gateway

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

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
		routeKey := client.ObjectKey{Namespace: route.Namespace, Name: route.Name}
		var accepted []listenerRef
		for _, listener := range listeners {
			if len(c.modelRoutes[listener]) != 0 && isModelPostPath(entryPath) {
				if c.mcpConflicts[routeKey] == nil {
					c.mcpConflicts[routeKey] = make(map[listenerRef]string)
				}

				c.mcpConflicts[routeKey][listener] = fmt.Sprintf(
					"path %q conflicts with model operations on listener %q", entryPath, listener.listenerName,
				)
				continue
			}

			accepted = append(accepted, listener)
		}

		if len(accepted) == 0 {
			continue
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

		for _, listener := range accepted {
			c.mcpRoutes[listener] = append(c.mcpRoutes[listener], compiled)
		}
	}

	return nil
}

func isModelPostPath(entryPath string) bool {
	return entryPath == aidataplane.ModelChatCompletionsPath ||
		entryPath == aidataplane.ModelResponsesPath ||
		entryPath == aidataplane.ModelMessagesPath
}

func (r *Reconciler) updateMCPRouteStatuses(
	ctx context.Context,
	routes []*mcpRoute,
	statuses []backendStatus,
	conflicts map[client.ObjectKey]map[listenerRef]string,
) error {
	backends := make(map[client.ObjectKey]metav1.Condition, len(statuses))
	for _, status := range statuses {
		backends[status.key] = status.condition
	}

	var errs []error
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

			errs = append(errs, fmt.Errorf("get MCPRoute %q for status: %w", key, err))
			continue
		}

		if route.UID != compiled.UID || route.Generation != compiled.Generation || !route.DeletionTimestamp.IsZero() {
			continue
		}

		desired := mcpRouteParentStatuses(&route, resolvedMCPRouteRefs(compiled, backends), conflicts[key])
		if apiequality.Semantic.DeepEqual(route.Status.Parents, desired) {
			continue
		}

		route.Status.Parents = desired
		if err := r.client.Status().Update(ctx, &route); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("update MCPRoute %q status: %w", key, err))
		}
	}

	return errors.Join(errs...)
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

func mcpRouteParentStatuses(
	route *gatewayv1alpha1.MCPRoute,
	resolved metav1.Condition,
	conflicts map[listenerRef]string,
) []gatewayv1alpha1.RouteParentStatus {
	var desired []gatewayv1alpha1.RouteParentStatus
	for _, ref := range route.Spec.ParentRefs {
		parent := gatewayv1alpha1.RouteParentStatus{ParentRef: ref, ControllerName: controllerName}
		for _, previous := range route.Status.Parents {
			if previous.ParentRef == ref && previous.ControllerName == controllerName {
				parent.Conditions = slices.Clone(previous.Conditions)
				break
			}
		}

		if message := mcpParentConflictMessage(route.Namespace, ref, conflicts); message != "" {
			meta.SetStatusCondition(&parent.Conditions, metav1.Condition{
				Type:               gatewayv1alpha1.ConditionAccepted,
				Status:             metav1.ConditionFalse,
				ObservedGeneration: route.Generation,
				Reason:             "PathConflict",
				Message:            message,
			})
		} else {
			meta.RemoveStatusCondition(&parent.Conditions, gatewayv1alpha1.ConditionAccepted)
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

func mcpParentConflictMessage(
	namespace string,
	ref gatewayv1alpha1.ParentReference,
	conflicts map[listenerRef]string,
) string {
	var messages []string
	gatewayKey := client.ObjectKey{Namespace: namespace, Name: ref.Name}
	for listener, message := range conflicts {
		if listener.gatewayKey != gatewayKey || (ref.SectionName != "" && ref.SectionName != listener.listenerName) {
			continue
		}

		messages = append(messages, message)
	}

	slices.Sort(messages)

	return strings.Join(messages, "; ")
}
