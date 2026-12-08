package mcpbackend

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// DiscoverTools 使用 API Server 当前的 MCP 服务配置及凭据探测工具目录。
func (s *Service) DiscoverTools(ctx context.Context, namespace, name string) ([]string, error) {
	service, err := s.mcpBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, translateRepositoryError(err)
	}

	if !service.DeletionTimestamp.IsZero() || service.Spec.BackendRef.Name == "" {
		return nil, ErrDiscoveryUnavailable
	}

	if errs := validation.ValidateMCPPath(service.Spec.Path, field.NewPath("path")); len(errs) != 0 {
		return nil, ErrDiscoveryUnavailable
	}

	backend, err := s.backends.GetFromAPI(ctx, namespace, service.Spec.BackendRef.Name)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
	}

	if err != nil {
		return nil, err
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend has no available endpoints", ErrDiscoveryUnavailable)
	}

	auth, err := upstream.ResolveAuthentication(ctx, s.credentials, namespace, service.Spec.SecurityPolicy)
	if errors.Is(err, upstream.ErrCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryCredentialUnavailable, err)
	}

	if err != nil {
		return nil, err
	}

	path := ptr.Deref(service.Spec.Path, "/mcp")
	names, err := repository.DiscoverMCPTools(ctx, backend, path, auth.Header, auth.Value)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}

		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	}

	// 上游可控制工具名，过滤回显凭据的结果。
	return slices.DeleteFunc(names, auth.EchoesCredential), nil
}
