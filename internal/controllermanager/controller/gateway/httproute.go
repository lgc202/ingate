package gateway

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type httpRouteBinding struct {
	gatewayKey   client.ObjectKey
	listenerName string
	match        dataplane.Route
	backendName  string
}

type httpRouteParentResolution struct {
	parentRef      gatewayv1alpha1.ParentReference
	accepted       bool
	reason         string
	message        string
	missingBackend string
}

func (r *resolution) selectHTTPRoutes(
	routes []*httpRoute,
	backends []*networkBackend,
) {
	gatewaysByKey := make(map[client.ObjectKey]*gatewayv1alpha1.Gateway, len(r.gateways))
	for _, gateway := range r.gateways {
		gatewaysByKey[client.ObjectKeyFromObject(gateway)] = gateway
	}

	backendsByKey := make(map[client.ObjectKey]*networkBackend, len(backends))
	for _, backend := range backends {
		backendsByKey[backend.key] = backend
	}

	used := make(map[client.ObjectKey]bool)
	for _, route := range routes {
		if !route.DeletionTimestamp.IsZero() {
			continue
		}

		parents := make([]httpRouteParentResolution, 0, len(route.parents))
		for _, parent := range route.parents {
			key := client.ObjectKey{Namespace: route.Namespace, Name: parent.Name}
			state := r.attachHTTPRouteParent(route, parent, gatewaysByKey[key], backendsByKey, used)
			for _, rule := range route.rules {
				for _, ref := range rule.refs {
					key := client.ObjectKey{Namespace: route.Namespace, Name: ref.Name}
					if backendsByKey[key] == nil && state.missingBackend == "" {
						state.missingBackend = ref.Name
					}
				}
			}

			parents = append(parents, state)
		}

		r.parents = append(r.parents, parents...)
		r.statuses = append(r.statuses, &httpRouteStatus{route: route, parents: parents})
	}

	keys := slices.SortedFunc(maps.Keys(used), func(a, b client.ObjectKey) int {
		return cmp.Compare(a.String(), b.String())
	})
	for _, key := range keys {
		r.backends = append(r.backends, backendsByKey[key])
	}
}

func (r *resolution) attachHTTPRouteParent(
	route *httpRoute,
	parent gatewayv1alpha1.ParentReference,
	gateway *gatewayv1alpha1.Gateway,
	backends map[client.ObjectKey]*networkBackend,
	used map[client.ObjectKey]bool,
) httpRouteParentResolution {
	state := httpRouteParentResolution{
		parentRef: parent,
		reason:    "NoMatchingParent",
		message:   "no accepted HTTP listener matches the parent reference",
	}
	if gateway == nil {
		return state
	}

	for _, listener := range gateway.Spec.Listeners {
		if !isHTTPProtocol(listener.Protocol) {
			continue
		}

		if parent.SectionName != "" && parent.SectionName != listener.Name {
			continue
		}

		state.accepted = true
		state.reason = "Accepted"
		state.message = "attached to at least one HTTP listener"
		r.bindHTTPRouteRules(route, client.ObjectKeyFromObject(gateway), listener.Name, backends, used)
	}

	return state
}

func (r *resolution) bindHTTPRouteRules(
	route *httpRoute,
	gatewayKey client.ObjectKey,
	listenerName string,
	backends map[client.ObjectKey]*networkBackend,
	used map[client.ObjectKey]bool,
) {
	for _, rule := range route.rules {
		// API 只接受单个目标，异常的多引用不能被静默裁剪为第一个。
		backendName := ""
		if len(rule.refs) == 1 {
			key := client.ObjectKey{Namespace: route.Namespace, Name: rule.refs[0].Name}
			if backends[key] != nil {
				backendName = path.Join(key.Namespace, key.Name)
				used[key] = true
			}
		}

		for _, match := range rule.matches {
			r.bindings = append(r.bindings, httpRouteBinding{
				gatewayKey:   gatewayKey,
				listenerName: listenerName,
				match:        match,
				backendName:  backendName,
			})
		}
	}
}

func (r *Reconciler) updateHTTPRouteStatuses(
	ctx context.Context,
	statuses []*httpRouteStatus,
) error {
	var errs []error
	for _, status := range statuses {
		compiled := status.route
		if !compiled.DeletionTimestamp.IsZero() {
			continue
		}

		key := client.ObjectKey{Namespace: compiled.Namespace, Name: compiled.Name}
		var route gatewayv1alpha1.HTTPRoute
		if err := r.client.Get(ctx, key, &route); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}

			errs = append(errs, fmt.Errorf("get HTTPRoute %q for status: %w", key.String(), err))
			continue
		}

		// 缓存可以先看到新声明；旧编译结果不能确认新对象、新一代或正在删除的对象。
		if route.UID != compiled.UID || route.Generation != compiled.Generation || !route.DeletionTimestamp.IsZero() {
			continue
		}

		desired := make([]gatewayv1alpha1.RouteParentStatus, 0, len(status.parents))
		for _, state := range status.parents {
			parent := gatewayv1alpha1.RouteParentStatus{
				ParentRef:      state.parentRef,
				ControllerName: controllerName,
			}
			for _, previous := range route.Status.Parents {
				if previous.ParentRef == state.parentRef && previous.ControllerName == controllerName {
					parent.Conditions = slices.Clone(previous.Conditions)
					break
				}
			}

			accepted := acceptedCondition(route.Generation)
			accepted.Reason = state.reason
			accepted.Message = state.message
			if !state.accepted {
				accepted.Status = metav1.ConditionFalse
			}

			meta.SetStatusCondition(&parent.Conditions, accepted)

			resolved := metav1.Condition{
				Type:               "ResolvedRefs",
				Status:             metav1.ConditionTrue,
				ObservedGeneration: route.Generation,
				Reason:             "ResolvedRefs",
				Message:            "all Backend references resolve",
			}
			if state.missingBackend != "" {
				resolved.Status = metav1.ConditionFalse
				resolved.Reason = "BackendNotFound"
				resolved.Message = fmt.Sprintf("Backend %q does not exist", state.missingBackend)
			}

			meta.SetStatusCondition(&parent.Conditions, resolved)
			desired = append(desired, parent)
		}

		// 仅替换本控制器拥有的父状态，保留其他控制器的记录。
		for _, parent := range route.Status.Parents {
			if parent.ControllerName != controllerName {
				desired = append(desired, parent)
			}
		}

		if apiequality.Semantic.DeepEqual(route.Status.Parents, desired) {
			continue
		}

		route.Status.Parents = desired
		if err := r.client.Status().Update(ctx, &route); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("update HTTPRoute %q status: %w", key.String(), err))
		}
	}

	return errors.Join(errs...)
}

func compileHTTPListeners(result resolution) []dataplane.Listener {
	routesByListener := make(map[listenerRef][]dataplane.Route)
	for _, binding := range result.bindings {
		ref := listenerRef{gatewayKey: binding.gatewayKey, listenerName: binding.listenerName}
		match := binding.match
		match.BackendName = binding.backendName
		routesByListener[ref] = append(routesByListener[ref], match)
	}

	listenersByPort := make(map[int32]*dataplane.Listener)
	for _, gateway := range result.gateways {
		gatewayKey := client.ObjectKeyFromObject(gateway)
		for _, listener := range gateway.Spec.Listeners {
			group := listenersByPort[listener.Port]
			if group == nil {
				group = &dataplane.Listener{Port: listener.Port}
				listenersByPort[listener.Port] = group
			}

			ref := listenerRef{gatewayKey: gatewayKey, listenerName: listener.Name}
			group.Hosts = append(group.Hosts, dataplane.Host{
				Name:     path.Join("gateway", gatewayKey.Namespace, gatewayKey.Name, "listener", listener.Name),
				Hostname: listener.Hostname,
				Routes:   routesByListener[ref],
			})
		}
	}

	var listeners []dataplane.Listener
	for _, port := range slices.Sorted(maps.Keys(listenersByPort)) {
		listeners = append(listeners, *listenersByPort[port])
	}

	return listeners
}

func defaultHTTPRoutePath(path *gatewayv1alpha1.PathMatch) gatewayv1alpha1.PathMatch {
	result := gatewayv1alpha1.PathMatch{Type: gatewayv1alpha1.PathMatchPrefix, Value: "/"}
	if path != nil {
		if path.Type != "" {
			result.Type = path.Type
		}

		if path.Value != "" {
			result.Value = path.Value
		}
	}

	if result.Type == gatewayv1alpha1.PathMatchPrefix && result.Value != "/" {
		result.Value = strings.TrimSuffix(result.Value, "/")
	}

	return result
}
