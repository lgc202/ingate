package projection

import (
	"context"
	"time"

	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/types"
)

// MCPRoute 保存单行路由投影，JSON 数组保留父引用和后端引用的声明顺序。
type MCPRoute struct {
	ID             uint64                  `gorm:"column:id;primaryKey;autoIncrement"`
	Namespace      string                  `gorm:"column:namespace"`
	Name           string                  `gorm:"column:name"`
	DisplayName    string                  `gorm:"column:display_name"`
	Version        string                  `gorm:"column:version"`
	CreatedAt      time.Time               `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt      time.Time               `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
	Parents        []RouteParent           `gorm:"column:parents;serializer:json"`
	Path           string                  `gorm:"column:path"`
	BackendRefs    []MCPRouteBackendRef    `gorm:"column:backend_refs;serializer:json"`
	Authentication *MCPRouteAuthentication `gorm:"column:authentication;serializer:json"`
}

// MCPRouteBackendRef 保存后端名称、工具前缀和上游工具白名单。
type MCPRouteBackendRef struct {
	Name string `json:"name"`
	// ToolPrefix 是该引用在路由内唯一的对外工具名前缀。
	ToolPrefix string   `json:"toolPrefix"`
	Tools      []string `json:"tools,omitempty"`
}

// MCPRouteAuthentication 保存路由鉴权模式及调用方授权。
type MCPRouteAuthentication struct {
	Mode   string          `json:"mode"`
	Grants []MCPRouteGrant `json:"grants,omitempty"`
}

// MCPRouteGrant 保存调用方的稳定名称及授权工具范围。
type MCPRouteGrant struct {
	ConsumerName string   `json:"consumerName"`
	Tools        []string `json:"tools,omitempty"`
}

// TableName 返回路由投影表名。
func (MCPRoute) TableName() string {
	return "mcproutes"
}

// UpsertMCPRoute 在一个事务中替换完整路由投影，不拼接跨表配置。
func (s *Store) UpsertMCPRoute(ctx context.Context, route MCPRoute) error {
	return upsert(s.db.WithContext(ctx), &route, "display_name", "version", "created_at", "parents", "path", "backend_refs", "authentication")
}

// DeleteMCPRoute 删除整个路由投影，不存在时成功返回。
func (s *Store) DeleteMCPRoute(ctx context.Context, namespace, name string) error {
	return deleteByKey[MCPRoute](s.db.WithContext(ctx), namespace, name)
}

// ListMCPRouteKeys 返回所有已投影对象的空间和名称，供启动对账使用。
func (s *Store) ListMCPRouteKeys(ctx context.Context) ([]types.NamespacedName, error) {
	return listKeys[MCPRoute](s.db.WithContext(ctx))
}

// GetMCPRoute 读取完整路由投影，JSON 解码失败时不返回部分配置。
func (s *Store) GetMCPRoute(ctx context.Context, namespace, name string) (MCPRoute, error) {
	return getByKey[MCPRoute](s.db.WithContext(ctx), namespace, name)
}

// ListMCPRoutes 在指定命名空间的同一快照中按稳定名称分页，筛选和总数使用相同条件。
func (s *Store) ListMCPRoutes(ctx context.Context, params RouteListParams) (Page[MCPRoute], error) {
	var result Page[MCPRoute]
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		var err error
		result, err = listRoutePage[MCPRoute](tx, params, "JSON_CONTAINS(backend_refs, JSON_OBJECT('name', ?))")

		return err
	})
	if err != nil {
		return Page[MCPRoute]{}, err
	}

	return result, nil
}
