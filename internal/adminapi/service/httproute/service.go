package httproute

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const defaultPageSize = 50

var (
	// ErrInvalidArgument 表示路由参数不合法。
	ErrInvalidArgument = errors.New("invalid route argument")
	// ErrAlreadyExists 表示生成的资源标识已存在。
	ErrAlreadyExists = errors.New("route already exists")
	// ErrNotFound 表示指定路由不存在。
	ErrNotFound = errors.New("route not found")
	// ErrConflict 表示路由版本已发生变化。
	ErrConflict = errors.New("route version conflict")
)

var repositoryErrors = resource.Errors{
	Invalid: ErrInvalidArgument, AlreadyExists: ErrAlreadyExists, NotFound: ErrNotFound, Conflict: ErrConflict,
}

// CreateParams 保存创建 HTTPRoute 所需的参数。
type CreateParams struct {
	Namespace   string
	DisplayName string
	ParentRefs  []gatewayv1alpha1.ParentReference
	Rules       []gatewayv1alpha1.HTTPRouteRule
	RateLimit   *gatewayv1alpha1.RouteRateLimitConfig
}

// UpdateParams 保存完整替换 HTTPRoute 可编辑配置所需的参数。
type UpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	ParentRefs  []gatewayv1alpha1.ParentReference
	Rules       []gatewayv1alpha1.HTTPRouteRule
	RateLimit   *gatewayv1alpha1.RouteRateLimitConfig
}

// ListParams 保存分页、展示名称包含匹配、Gateway 和后端精确筛选条件。
type ListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

// Service 实现 HTTPRoute 管理用例。
type Service struct {
	routes *repository.HTTPRoute
}

// New 创建 HTTPRoute Service。
func New(routes *repository.HTTPRoute) *Service {
	return &Service{routes: routes}
}

// Create 生成稳定资源标识并创建 HTTPRoute，不按展示名称去重。
func (s *Service) Create(
	ctx context.Context,
	params CreateParams,
) (repository.HTTPRouteInfo, error) {
	route := &gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "httproute-" + strings.ToLower(rand.Text()),
		},
		Spec: gatewayv1alpha1.HTTPRouteSpec{
			DisplayName: params.DisplayName,
			ParentRefs:  params.ParentRefs,
			Rules:       params.Rules,
			RateLimit:   params.RateLimit,
		},
	}

	created, err := s.routes.Create(ctx, route)
	if err != nil {
		return repository.HTTPRouteInfo{}, repositoryErrors.Translate(err)
	}

	return created, nil
}

// Get 读取指定 HTTPRoute。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
) (repository.HTTPRouteInfo, error) {
	route, err := s.routes.Get(ctx, namespace, name)
	if err != nil {
		return repository.HTTPRouteInfo{}, repositoryErrors.Translate(err)
	}

	return route, nil
}

// List 分页列出 HTTPRoute。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.HTTPRoutePage, error) {
	if params.PageSize == 0 {
		params.PageSize = defaultPageSize
	}

	if params.PageNum == 0 {
		params.PageNum = 1
	}

	page, err := s.routes.List(ctx, repository.HTTPRouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return repository.HTTPRoutePage{}, repositoryErrors.Translate(err)
	}

	return page, nil
}

// Update 完整替换 HTTPRoute 的可编辑配置，并检查调用方读取的版本。
func (s *Service) Update(
	ctx context.Context,
	params UpdateParams,
) (repository.HTTPRouteInfo, error) {
	route := &gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: gatewayv1alpha1.HTTPRouteSpec{
			DisplayName: params.DisplayName,
			ParentRefs:  params.ParentRefs,
			Rules:       params.Rules,
			RateLimit:   params.RateLimit,
		},
	}

	updated, err := s.routes.Update(ctx, route)
	if err != nil {
		return repository.HTTPRouteInfo{}, repositoryErrors.Translate(err)
	}

	return updated, nil
}

// Delete 删除指定 HTTPRoute。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return repositoryErrors.Translate(s.routes.Delete(ctx, namespace, name))
}
