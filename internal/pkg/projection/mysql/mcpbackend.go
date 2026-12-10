package mysql

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/types"
)

// MCPBackend 保存 MCP 服务的单行查询投影，认证部分仅包含配置与引用。
type MCPBackend struct {
	ID             uint64                  `gorm:"column:id;primaryKey;autoIncrement"`
	Namespace      string                  `gorm:"column:namespace"`
	Name           string                  `gorm:"column:name"`
	DisplayName    string                  `gorm:"column:display_name"`
	BackendName    string                  `gorm:"column:backend_name"`
	Path           string                  `gorm:"column:path"`
	SecurityPolicy *UpstreamSecurityPolicy `gorm:"column:security_policy;serializer:json"`
	Version        string                  `gorm:"column:version"`
	CreatedAt      time.Time               `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt      time.Time               `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
}

// MCPBackendPage 保存当前页和应用相同筛选条件的总数。
type MCPBackendPage = Page[MCPBackend]

// TableName 返回 MCP 服务投影表名。
func (MCPBackend) TableName() string {
	return "mcpbackends"
}

// UpsertMCPBackend 在一个事务中替换完整 MCP 服务投影，包括清除认证策略。
func (s *Store) UpsertMCPBackend(ctx context.Context, backend MCPBackend) error {
	return upsert(s.db.WithContext(ctx), &backend, "display_name", "backend_name", "path", "security_policy", "version", "created_at")
}

// DeleteMCPBackend 删除整个 MCP 服务投影，不存在时成功返回。
func (s *Store) DeleteMCPBackend(ctx context.Context, namespace, name string) error {
	return deleteByKey[MCPBackend](s.db.WithContext(ctx), namespace, name)
}

// ListMCPBackendKeys 返回所有已投影对象的空间和名称，供启动对账使用。
func (s *Store) ListMCPBackendKeys(ctx context.Context) ([]types.NamespacedName, error) {
	return listKeys[MCPBackend](s.db.WithContext(ctx))
}

// GetMCPBackend 读取完整 MCP 服务投影。
func (s *Store) GetMCPBackend(ctx context.Context, namespace, name string) (MCPBackend, error) {
	return getByKey[MCPBackend](s.db.WithContext(ctx), namespace, name)
}

// ListMCPBackends 在指定命名空间的同一快照中按稳定名称分页，筛选和总数使用相同条件。
func (s *Store) ListMCPBackends(ctx context.Context, params ResourceListParams) (MCPBackendPage, error) {
	var result MCPBackendPage
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		query := filterDisplayName(
			tx.Model(&MCPBackend{}).Where("namespace = ?", params.Namespace),
			params.DisplayName,
		)

		if err := query.Count(&result.TotalCount).Error; err != nil {
			return fmt.Errorf("count MCPBackends: %w", err)
		}

		if err := page(query.Order("name"), params.PageSize, params.PageNum).Find(&result.Items).Error; err != nil {
			return fmt.Errorf("list MCPBackends: %w", err)
		}

		return nil
	})
	if err != nil {
		return MCPBackendPage{}, err
	}

	return result, nil
}
