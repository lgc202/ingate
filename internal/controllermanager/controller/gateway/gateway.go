package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type gatewayConflict struct {
	gateway           *gatewayv1alpha1.Gateway
	listenerName      string
	owner             *gatewayv1alpha1.Gateway
	ownerListenerName string
}

type listenerBinding struct {
	gateway  *gatewayv1alpha1.Gateway
	listener gatewayv1alpha1.Listener
}

func (r *resolution) selectGateways(gateways []gatewayv1alpha1.Gateway) {
	ordered := make([]*gatewayv1alpha1.Gateway, 0, len(gateways))
	for i := range gateways {
		if !gateways[i].DeletionTimestamp.IsZero() {
			continue
		}

		ordered = append(ordered, &gateways[i])
	}

	slices.SortFunc(ordered, func(a, b *gatewayv1alpha1.Gateway) int {
		return compareMeta(a.ObjectMeta, b.ObjectMeta)
	})

	var bindings []listenerBinding
	for _, candidate := range ordered {
		if conflict, found := findListenerConflict(candidate, bindings); found {
			r.gatewayConflicts = append(r.gatewayConflicts, conflict)
			continue
		}

		r.gateways = append(r.gateways, candidate)
		for _, listener := range candidate.Spec.Listeners {
			bindings = append(bindings, listenerBinding{gateway: candidate, listener: listener})
		}
	}
}

func (r *Reconciler) updateGatewayStatuses(
	ctx context.Context,
	gateways []gatewayv1alpha1.Gateway,
	conflicts []gatewayConflict,
	certificates map[string]*dataplane.ListenerTLSSettings,
	httpsSupported bool,
) error {
	byKey := make(map[client.ObjectKey]gatewayConflict, len(conflicts))
	for _, conflict := range conflicts {
		byKey[client.ObjectKeyFromObject(conflict.gateway)] = conflict
	}

	var errs []error
	for i := range gateways {
		compiled := &gateways[i]
		if !compiled.DeletionTimestamp.IsZero() {
			continue
		}

		key := client.ObjectKeyFromObject(compiled)
		var gateway gatewayv1alpha1.Gateway
		if err := r.client.Get(ctx, key, &gateway); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}

			errs = append(errs, fmt.Errorf("get Gateway %q for status: %w", key.String(), err))
			continue
		}

		// 发布的是派生版本，不能替尚未编译的新声明或正在删除的对象确认 ObservedGeneration。
		if gateway.UID != compiled.UID || gateway.Generation != compiled.Generation || !gateway.DeletionTimestamp.IsZero() {
			continue
		}

		condition := acceptedCondition(gateway.Generation)
		if conflict, found := byKey[key]; found {
			condition.Status = metav1.ConditionFalse
			condition.Reason = "ListenerConflict"
			condition.Message = fmt.Sprintf(
				"listener %q conflicts with Gateway %q listener %q",
				conflict.listenerName, client.ObjectKeyFromObject(conflict.owner).String(), conflict.ownerListenerName,
			)
		}

		changed := meta.SetStatusCondition(&gateway.Status.Conditions, condition)
		if condition.Status == metav1.ConditionTrue {
			changed = updateHTTPSConditions(&gateway, certificates, httpsSupported) || changed
		} else {
			changed = meta.RemoveStatusCondition(&gateway.Status.Conditions, "ResolvedRefs") || changed
			changed = meta.RemoveStatusCondition(&gateway.Status.Conditions, "Programmed") || changed
		}

		if !changed {
			continue
		}

		if err := r.client.Status().Update(ctx, &gateway); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("update Gateway %q status: %w", key.String(), err))
		}
	}

	return errors.Join(errs...)
}

func updateHTTPSConditions(
	gateway *gatewayv1alpha1.Gateway,
	certificates map[string]*dataplane.ListenerTLSSettings,
	httpsSupported bool,
) bool {
	condition := metav1.Condition{
		Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: gateway.Generation,
		Reason: "ResolvedRefs", Message: "HTTPS certificate references are valid",
	}
	hasHTTPS := false
	for _, listener := range gateway.Spec.Listeners {
		if listener.Protocol != gatewayv1alpha1.ProtocolHTTPS {
			continue
		}

		hasHTTPS = true
		entry := listenerEntry{origin: gateway.ObjectMeta, listener: listener}
		if certificates[entry.ResourceName()] == nil {
			condition.Status = metav1.ConditionFalse
			condition.Reason = "InvalidCertificateRef"
			condition.Message = fmt.Sprintf("listener %q requires a valid certificate for %q", listener.Name, listener.Hostname)

			break
		}
	}

	var changed bool
	if hasHTTPS {
		changed = meta.SetStatusCondition(&gateway.Status.Conditions, condition)
	} else {
		changed = meta.RemoveStatusCondition(&gateway.Status.Conditions, condition.Type)
	}

	if hasHTTPS && !httpsSupported {
		return meta.SetStatusCondition(&gateway.Status.Conditions, metav1.Condition{
			Type: "Programmed", Status: metav1.ConditionFalse, ObservedGeneration: gateway.Generation,
			Reason: "SecureADSRequired", Message: "HTTPS listeners require mTLS for ADS certificate delivery",
		}) || changed
	}

	return meta.RemoveStatusCondition(&gateway.Status.Conditions, "Programmed") || changed
}

func findListenerConflict(candidate *gatewayv1alpha1.Gateway, bindings []listenerBinding) (gatewayConflict, bool) {
	for _, listener := range candidate.Spec.Listeners {
		for _, binding := range bindings {
			if listener.Port != binding.listener.Port {
				continue
			}

			if listener.Protocol == binding.listener.Protocol && listener.Hostname != "" && binding.listener.Hostname != "" && listener.Hostname != binding.listener.Hostname {
				continue
			}

			return gatewayConflict{
				gateway:           candidate,
				listenerName:      listener.Name,
				owner:             binding.gateway,
				ownerListenerName: binding.listener.Name,
			}, true
		}
	}

	return gatewayConflict{}, false
}

func isHTTPProtocol(protocol gatewayv1alpha1.Protocol) bool {
	return protocol == gatewayv1alpha1.ProtocolHTTP || protocol == gatewayv1alpha1.ProtocolHTTPS
}
