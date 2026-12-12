package aibackend

import (
	"context"
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
)

// DiscoveredModel 是用于选型的上游模型摘要。
type DiscoveredModel = repository.DiscoveredModel

// DiscoverModels 使用模型服务绑定的网络后端和上游凭据，实时请求一次上游 GET <prefix>/models。
// 探测结果仅返回给调用方用于界面选型，不持久化；凭据原文仅用于本次出站请求头，绝不返回或记录。
func (s *Service) DiscoverModels(
	ctx context.Context,
	namespace, name string,
) ([]DiscoveredModel, error) {
	aiBackend, err := s.aiBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, resource.Translate(err)
	}

	if !aiBackend.DeletionTimestamp.IsZero() {
		return nil, fmt.Errorf("%w: model backend is being deleted", ErrDiscoveryUnavailable)
	}

	backend, err := s.backends.GetFromAPI(ctx, namespace, aiBackend.Spec.BackendRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
		}

		return nil, err
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend is being deleted or has no endpoints", ErrDiscoveryUnavailable)
	}

	auth, err := upstream.ResolveAuthentication(ctx, s.credentials, namespace, aiBackend.Spec.SecurityPolicy)
	if errors.Is(err, upstream.ErrCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	}

	if err != nil {
		return nil, err
	}

	models, err := repository.DiscoverModels(ctx, aiBackend.Spec.Schema, backend.Spec, auth.Header, auth.Value)
	switch {
	case errors.Is(err, repository.ErrDiscoveryUnauthorized):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	case errors.Is(err, repository.ErrDiscoveryFailed):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	case err != nil:
		return nil, err
	}

	return models, nil
}
