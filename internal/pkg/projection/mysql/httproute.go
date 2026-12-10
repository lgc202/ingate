package mysql

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/types"
)

// HTTPRoute 保存单行路由投影，JSON 数组保留配置的声明顺序。
type HTTPRoute struct {
	ID          uint64              `gorm:"column:id;primaryKey;autoIncrement"`
	Namespace   string              `gorm:"column:namespace"`
	Name        string              `gorm:"column:name"`
	DisplayName string              `gorm:"column:display_name"`
	Version     string              `gorm:"column:version"`
	CreatedAt   time.Time           `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt   time.Time           `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
	Parents     []HTTPRouteParent   `gorm:"column:parents;serializer:json"`
	Rules       []HTTPRouteRule     `gorm:"column:rules;serializer:json"`
	RateLimit   *HTTPRouteRateLimit `gorm:"column:rate_limit;serializer:json"`
}

// HTTPRouteParent 保存路由 JSON 中的一个 Gateway 引用。
type HTTPRouteParent = RouteParent

// HTTPRouteRule 保存有序规则配置，Name 不决定匹配优先级。
type HTTPRouteRule struct {
	Name        string                `json:"name,omitempty"`
	Matches     []HTTPRouteMatch      `json:"matches"`
	BackendRefs []HTTPRouteBackendRef `json:"backendRefs"`
}

// HTTPRouteMatch 保存 API Server 已展开缺省值的路径条件。
type HTTPRouteMatch struct {
	PathType  string `json:"pathType"`
	PathValue string `json:"pathValue"`
}

// HTTPRouteBackendRef 保存规则引用的稳定 Backend 名称。
type HTTPRouteBackendRef struct {
	Name string `json:"name"`
}

// HTTPRouteRateLimit 保存请求限流配置及规则的声明顺序。
type HTTPRouteRateLimit struct {
	FailureMode string                   `json:"failureMode"`
	Rules       []HTTPRouteRateLimitRule `json:"rules"`
}

// HTTPRouteRateLimitRule 保存固定窗口内的请求上限。
type HTTPRouteRateLimitRule struct {
	Name   string `json:"name"`
	Metric string `json:"metric"`
	Window string `json:"window"`
	Limit  int64  `json:"limit"`
}

// HTTPRouteListParams 限定一个命名空间内路由列表的分页和常用筛选条件。
type HTTPRouteListParams = RouteListParams

// HTTPRoutePage 保存当前页和应用相同筛选条件的总数。
type HTTPRoutePage = Page[HTTPRoute]

// TableName 返回路由投影表名。
func (HTTPRoute) TableName() string {
	return "httproutes"
}

// UpsertHTTPRoute 在一个事务中替换完整路由投影，不拼接跨表配置。
func (s *Store) UpsertHTTPRoute(ctx context.Context, route HTTPRoute) error {
	return upsert(s.db.WithContext(ctx), &route, "display_name", "version", "created_at", "parents", "rules", "rate_limit")
}

// DeleteHTTPRoute 删除整个路由投影，不存在时成功返回。
func (s *Store) DeleteHTTPRoute(ctx context.Context, namespace, name string) error {
	return deleteByKey[HTTPRoute](s.db.WithContext(ctx), namespace, name)
}

// ListHTTPRouteKeys 返回所有已投影对象的空间和名称，供启动对账使用。
func (s *Store) ListHTTPRouteKeys(ctx context.Context) ([]types.NamespacedName, error) {
	return listKeys[HTTPRoute](s.db.WithContext(ctx))
}

// GetHTTPRoute 读取完整路由投影，JSON 解码失败时不返回部分配置。
func (s *Store) GetHTTPRoute(ctx context.Context, namespace, name string) (HTTPRoute, error) {
	return getByKey[HTTPRoute](s.db.WithContext(ctx), namespace, name)
}

// ListHTTPRoutes 在指定命名空间的同一快照中按稳定名称分页，筛选和总数使用相同条件。
func (s *Store) ListHTTPRoutes(ctx context.Context, params HTTPRouteListParams) (HTTPRoutePage, error) {
	var result HTTPRoutePage
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		query := filterDisplayName(
			tx.Model(&HTTPRoute{}).Where("namespace = ?", params.Namespace),
			params.DisplayName,
		)
		if params.GatewayName != "" {
			query = query.Where("JSON_CONTAINS(parents, JSON_OBJECT('name', ?))", params.GatewayName)
		}

		if params.BackendName != "" {
			query = query.Where("JSON_CONTAINS(rules, JSON_OBJECT('backendRefs', JSON_ARRAY(JSON_OBJECT('name', ?))))", params.BackendName)
		}

		if err := query.Count(&result.TotalCount).Error; err != nil {
			return fmt.Errorf("count HTTPRoutes: %w", err)
		}

		if err := page(query.Order("name"), params.PageSize, params.PageNum).Find(&result.Items).Error; err != nil {
			return fmt.Errorf("list HTTPRoutes: %w", err)
		}

		return nil
	})
	if err != nil {
		return HTTPRoutePage{}, err
	}

	return result, nil
}
