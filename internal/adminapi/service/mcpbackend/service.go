// Package mcpbackend 实现MCP 服务资源的管理用例。
package mcpbackend

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const defaultPageSize = 50

var (
	// ErrInvalidArgument 表示MCP 服务参数不合法。
	ErrInvalidArgument = errors.New("invalid MCPBackend argument")
	// ErrAlreadyExists 表示生成的资源标识已存在。
	ErrAlreadyExists = errors.New("MCPBackend already exists")
	// ErrNotFound 表示指定MCP 服务不存在。
	ErrNotFound = errors.New("MCPBackend not found")
	// ErrConflict 表示MCP 服务版本已发生变化。
	ErrConflict = errors.New("MCPBackend version conflict")
	// ErrDiscoveryUnavailable 表示 MCP 服务的网络配置不可用。
	ErrDiscoveryUnavailable = errors.New("MCPBackend tool discovery unavailable")
	// ErrDiscoveryCredentialUnavailable 表示 MCP 服务的上游凭据不可用。
	ErrDiscoveryCredentialUnavailable = errors.New("MCPBackend upstream credential unavailable")
	// ErrDiscoveryFailed 表示上游 MCP 工具目录探测失败。
	ErrDiscoveryFailed = errors.New("MCPBackend upstream tool discovery failed")
)

// CreateParams 保存创建 MCPBackend 所需的参数。
type CreateParams struct {
	Namespace      string
	DisplayName    string
	BackendRef     gatewayv1alpha1.BackendReference
	Path           *string
	SecurityPolicy *gatewayv1alpha1.UpstreamSecurityPolicy
}

// UpdateParams 保存完整替换 MCPBackend 可编辑配置所需的参数。
type UpdateParams struct {
	Namespace      string
	Name           string
	Version        string
	DisplayName    string
	BackendRef     gatewayv1alpha1.BackendReference
	Path           *string
	SecurityPolicy *gatewayv1alpha1.UpstreamSecurityPolicy
}

// ListParams 保存分页、展示名称包含匹配与聚合摘要开关。
type ListParams struct {
	Namespace      string
	PageSize       int32
	PageNum        int32
	DisplayName    string
	IncludeSummary bool
}

// Service 实现 MCPBackend 管理用例及可选的连接与凭据摘要聚合。
type Service struct {
	mcpBackends *repository.MCPBackend
	backends    *repository.Backend
	credentials *repository.Credential
}

// New 创建 MCPBackend Service。
func New(
	mcpBackends *repository.MCPBackend,
	backends *repository.Backend,
	credentials *repository.Credential,
) *Service {
	return &Service{
		mcpBackends: mcpBackends,
		backends:    backends,
		credentials: credentials,
	}
}

// Create 生成稳定资源标识并创建 MCPBackend，不按展示名称去重。
func (s *Service) Create(
	ctx context.Context,
	params CreateParams,
) (repository.MCPBackendInfo, error) {
	backend := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "mcpbackend-" + strings.ToLower(rand.Text()),
		},
		Spec: gatewayv1alpha1.MCPBackendSpec{
			DisplayName:    params.DisplayName,
			BackendRef:     params.BackendRef,
			Path:           params.Path,
			SecurityPolicy: params.SecurityPolicy,
		},
	}

	created, err := s.mcpBackends.Create(ctx, backend)
	if err != nil {
		return repository.MCPBackendInfo{}, translateRepositoryError(err)
	}

	return created, nil
}

// Get 读取指定 MCPBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (repository.MCPBackendInfo, error) {
	backend, err := s.mcpBackends.Get(ctx, namespace, name)
	if err != nil {
		return repository.MCPBackendInfo{}, translateRepositoryError(err)
	}

	if includeSummary {
		items := []repository.MCPBackendInfo{backend}
		if err := s.enrichSummaries(ctx, namespace, items); err != nil {
			return repository.MCPBackendInfo{}, translateRepositoryError(err)
		}

		backend = items[0]
	}

	return backend, nil
}

// List 分页列出 MCPBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.MCPBackendPage, error) {
	if params.PageSize == 0 {
		params.PageSize = defaultPageSize
	}

	if params.PageNum == 0 {
		params.PageNum = 1
	}

	page, err := s.mcpBackends.List(ctx, repository.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return repository.MCPBackendPage{}, translateRepositoryError(err)
	}

	if params.IncludeSummary && len(page.Items) > 0 {
		if err := s.enrichSummaries(ctx, params.Namespace, page.Items); err != nil {
			return repository.MCPBackendPage{}, translateRepositoryError(err)
		}
	}

	return page, nil
}

// Update 完整替换 MCPBackend 的可编辑配置，并检查调用方读取的版本。
func (s *Service) Update(
	ctx context.Context,
	params UpdateParams,
) (repository.MCPBackendInfo, error) {
	backend := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: gatewayv1alpha1.MCPBackendSpec{
			DisplayName:    params.DisplayName,
			BackendRef:     params.BackendRef,
			Path:           params.Path,
			SecurityPolicy: params.SecurityPolicy,
		},
	}

	updated, err := s.mcpBackends.Update(ctx, backend)
	if err != nil {
		return repository.MCPBackendInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 删除指定 MCPBackend。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.mcpBackends.Delete(ctx, namespace, name))
}

func (s *Service) enrichSummaries(
	ctx context.Context,
	namespace string,
	items []repository.MCPBackendInfo,
) error {
	refNames := make([]string, 0, len(items))
	for _, item := range items {
		if item.BackendRef.Name != "" {
			refNames = append(refNames, item.BackendRef.Name)
		}
	}

	loaded, err := s.backends.GetByNames(ctx, namespace, refNames)
	if err != nil {
		return err
	}

	for i := range items {
		item := &items[i]
		if found, ok := loaded[item.BackendRef.Name]; ok {
			item.Backend = &found
		}

		if item.SecurityPolicy == nil {
			continue
		}

		summary, err := s.credentialSummary(ctx, namespace, *item)
		if err != nil {
			return err
		}

		item.CredentialSummary = summary
	}

	return nil
}

func (s *Service) credentialSummary(
	ctx context.Context,
	namespace string,
	item repository.MCPBackendInfo,
) (*repository.UpstreamCredentialSummary, error) {
	current, err := s.mcpBackends.GetFromAPI(ctx, namespace, item.Name)
	if errors.Is(err, repository.ErrNotFound) {
		// 对象已删除而投影尚未更新，保留投影配置并标记为待观测。
		return upstream.CredentialSummary(ctx, s.credentials, namespace, item.SecurityPolicy, nil, 0, nil)
	}

	if err != nil {
		return nil, err
	}

	return upstream.CredentialSummary(ctx, s.credentials, namespace,
		item.SecurityPolicy, current.Spec.SecurityPolicy, current.Generation, current.Status.Conditions)
}

func translateRepositoryError(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
