package store

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func resourceFromObject[S any](obj metav1.Object, spec S) types.Resource[S] {
	return types.Resource[S]{
		Namespace:   obj.GetNamespace(),
		Name:        obj.GetName(),
		Version:     obj.GetResourceVersion(),
		CreateTime:  obj.GetCreationTimestamp().Time,
		UID:         string(obj.GetUID()),
		Terminating: !obj.GetDeletionTimestamp().IsZero(),
		Spec:        spec,
	}
}

func translateK8sError(err error) error {
	switch {
	case apierrors.IsBadRequest(err), apierrors.IsInvalid(err), apierrors.IsResourceExpired(err):
		return fmt.Errorf("%w: %w", errno.ErrInvalid, err)
	case apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %w", errno.ErrAlreadyExists, err)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	case apierrors.IsConflict(err):
		return fmt.Errorf("%w: %w", errno.ErrConflict, err)
	default:
		return err
	}
}

func translateDBError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	}

	return err
}

func upstreamSecurityPolicyFromDB(policy *jsonb.UpstreamSecurityPolicy) *gatewayv1alpha1.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &gatewayv1alpha1.UpstreamSecurityPolicy{Type: gatewayv1alpha1.UpstreamSecurityPolicyType(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: auth.SecretName},
			Header:    auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
