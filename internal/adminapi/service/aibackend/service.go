// Package aibackend 实现模型服务资源的管理用例。
package aibackend

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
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
	probeClient func(tlsServerName string) *http.Client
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
		return repository.AIBackendInfo{}, translateRepositoryError(err)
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
		return repository.AIBackendInfo{}, translateRepositoryError(err)
	}

	if includeSummary {
		items := []repository.AIBackendInfo{backend}
		if err := s.enrichSummaries(ctx, namespace, items); err != nil {
			return repository.AIBackendInfo{}, translateRepositoryError(err)
		}

		backend = items[0]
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
		return repository.AIBackendPage{}, translateRepositoryError(err)
	}

	if params.IncludeSummary && len(page.Items) > 0 {
		if err := s.enrichSummaries(ctx, params.Namespace, page.Items); err != nil {
			return repository.AIBackendPage{}, translateRepositoryError(err)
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
		return repository.AIBackendInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 删除指定 AIBackend。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.aiBackends.Delete(ctx, namespace, name))
}

func (s *Service) enrichSummaries(
	ctx context.Context,
	namespace string,
	items []repository.AIBackendInfo,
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
	item repository.AIBackendInfo,
) (*repository.UpstreamCredentialSummary, error) {
	current, err := s.aiBackends.GetFromAPI(ctx, namespace, item.Name)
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
