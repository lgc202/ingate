// Package aibackend 实现模型服务资源的管理用例。
package aibackend

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const defaultPageSize = 50

var (
	// ErrInvalidArgument 表示模型服务参数不合法。
	ErrInvalidArgument = errors.New("invalid AIBackend argument")
	// ErrAlreadyExists 表示生成的资源标识已存在。
	ErrAlreadyExists = errors.New("AIBackend already exists")
	// ErrNotFound 表示指定模型服务不存在。
	ErrNotFound = errors.New("AIBackend not found")
	// ErrConflict 表示模型服务版本已发生变化。
	ErrConflict = errors.New("AIBackend version conflict")
	// ErrDiscoveryUnavailable 表示模型服务缺少关联的网络后端或上游节点，无法发起探测。
	ErrDiscoveryUnavailable = errors.New("AIBackend model discovery unavailable")
	// ErrDiscoveryAuthFailed 表示上游拒绝了绑定的 API Key 凭据。
	ErrDiscoveryAuthFailed = errors.New("AIBackend upstream authentication failed")
	// ErrDiscoveryFailed 表示探测上游 /models 接口失败或返回了无法解析的响应。
	ErrDiscoveryFailed = errors.New("AIBackend upstream model discovery failed")
)

var repositoryErrors = resource.Errors{
	Invalid: ErrInvalidArgument, AlreadyExists: ErrAlreadyExists, NotFound: ErrNotFound, Conflict: ErrConflict,
}

// CreateParams 保存创建 AIBackend 所需的参数。
type CreateParams struct {
	Namespace      string
	DisplayName    string
	BackendRef     gatewayv1alpha1.BackendReference
	Schema         gatewayv1alpha1.APISchema
	SecurityPolicy *gatewayv1alpha1.UpstreamSecurityPolicy
}

// UpdateParams 保存完整替换 AIBackend 可编辑配置所需的参数。
type UpdateParams struct {
	Namespace      string
	Name           string
	Version        string
	DisplayName    string
	BackendRef     gatewayv1alpha1.BackendReference
	Schema         gatewayv1alpha1.APISchema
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

// Service 实现 AIBackend 管理用例及可选的连接与凭据摘要聚合。
type Service struct {
	aiBackends  *repository.AIBackend
	backends    *repository.Backend
	credentials *repository.Credential
	summaries   upstream.Summaries
}

// New 创建 AIBackend Service。
func New(
	aiBackends *repository.AIBackend,
	backends *repository.Backend,
	credentials *repository.Credential,
) *Service {
	return &Service{
		aiBackends:  aiBackends,
		backends:    backends,
		credentials: credentials,
		summaries:   upstream.NewSummaries(backends, credentials),
	}
}

// Create 生成稳定资源标识并创建 AIBackend，不按展示名称去重。
func (s *Service) Create(
	ctx context.Context,
	params CreateParams,
) (repository.AIBackendInfo, error) {
	backend := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "aibackend-" + strings.ToLower(rand.Text()),
		},
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName:    params.DisplayName,
			BackendRef:     params.BackendRef,
			Schema:         params.Schema,
			SecurityPolicy: params.SecurityPolicy,
		},
	}

	created, err := s.aiBackends.Create(ctx, backend)
	if err != nil {
		return repository.AIBackendInfo{}, repositoryErrors.Translate(err)
	}

	return created, nil
}

// Get 读取指定 AIBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (repository.AIBackendInfo, error) {
	backend, err := s.aiBackends.Get(ctx, namespace, name)
	if err != nil {
		return repository.AIBackendInfo{}, repositoryErrors.Translate(err)
	}

	if includeSummary {
		if err := s.summaries.Get(ctx, namespace, &backend.UpstreamBackend, s.aiBackends.GetObservation); err != nil {
			return repository.AIBackendInfo{}, repositoryErrors.Translate(err)
		}
	}

	return backend, nil
}

// List 分页列出 AIBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.AIBackendPage, error) {
	if params.PageSize == 0 {
		params.PageSize = defaultPageSize
	}

	if params.PageNum == 0 {
		params.PageNum = 1
	}

	page, err := s.aiBackends.List(ctx, repository.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return repository.AIBackendPage{}, repositoryErrors.Translate(err)
	}

	if params.IncludeSummary && len(page.Items) > 0 {
		items := make([]*repository.UpstreamBackend, len(page.Items))
		for i := range page.Items {
			items[i] = &page.Items[i].UpstreamBackend
		}

		if err := s.summaries.Batch(ctx, params.Namespace, items, s.aiBackends.ListObservations); err != nil {
			return repository.AIBackendPage{}, repositoryErrors.Translate(err)
		}
	}

	return page, nil
}

// Update 完整替换 AIBackend 的可编辑配置，并检查调用方读取的版本。
func (s *Service) Update(
	ctx context.Context,
	params UpdateParams,
) (repository.AIBackendInfo, error) {
	backend := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName:    params.DisplayName,
			BackendRef:     params.BackendRef,
			Schema:         params.Schema,
			SecurityPolicy: params.SecurityPolicy,
		},
	}

	updated, err := s.aiBackends.Update(ctx, backend)
	if err != nil {
		return repository.AIBackendInfo{}, repositoryErrors.Translate(err)
	}

	return updated, nil
}

// Delete 删除指定 AIBackend。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return repositoryErrors.Translate(s.aiBackends.Delete(ctx, namespace, name))
}
