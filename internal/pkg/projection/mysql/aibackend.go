package mysql

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/types"
)

// AIBackend 保存模型服务的单行查询投影，只保存认证配置与引用。
type AIBackend struct {
	ID             uint64                  `gorm:"column:id;primaryKey;autoIncrement"`
	Namespace      string                  `gorm:"column:namespace"`
	Name           string                  `gorm:"column:name"`
	DisplayName    string                  `gorm:"column:display_name"`
	BackendName    string                  `gorm:"column:backend_name"`
	SchemaName     string                  `gorm:"column:schema_name"`
	SchemaPrefix   string                  `gorm:"column:schema_prefix"`
	SecurityPolicy *UpstreamSecurityPolicy `gorm:"column:security_policy;serializer:json"`
	Version        string                  `gorm:"column:version"`
	CreatedAt      time.Time               `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt      time.Time               `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
}

// AIBackendPage 保存当前页和应用相同筛选条件的总数。
type AIBackendPage = Page[AIBackend]

// TableName 返回模型服务投影表名。
func (AIBackend) TableName() string {
	return "aibackends"
}

// UpsertAIBackend 在一个事务中替换完整模型服务投影，包括空展示名与路径前缀。
func (s *Store) UpsertAIBackend(ctx context.Context, backend AIBackend) error {
	return upsert(s.db.WithContext(ctx), &backend, "display_name", "backend_name", "schema_name", "schema_prefix", "security_policy", "version", "created_at")
}

// DeleteAIBackend 删除整个模型服务投影，不存在时成功返回。
func (s *Store) DeleteAIBackend(ctx context.Context, namespace, name string) error {
	return deleteByKey[AIBackend](s.db.WithContext(ctx), namespace, name)
}

// ListAIBackendKeys 返回所有已投影对象的空间和名称，供启动对账使用。
func (s *Store) ListAIBackendKeys(ctx context.Context) ([]types.NamespacedName, error) {
	return listKeys[AIBackend](s.db.WithContext(ctx))
}

// GetAIBackend 读取完整模型服务投影。
func (s *Store) GetAIBackend(ctx context.Context, namespace, name string) (AIBackend, error) {
	return getByKey[AIBackend](s.db.WithContext(ctx), namespace, name)
}

// ListAIBackends 在指定命名空间的同一快照中按稳定名称分页，筛选和总数使用相同条件。
func (s *Store) ListAIBackends(ctx context.Context, params ResourceListParams) (AIBackendPage, error) {
	var result AIBackendPage
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		query := filterDisplayName(
			tx.Model(&AIBackend{}).Where("namespace = ?", params.Namespace),
			params.DisplayName,
		)

		if err := query.Count(&result.TotalCount).Error; err != nil {
			return fmt.Errorf("count AIBackends: %w", err)
		}

		if err := page(query.Order("name"), params.PageSize, params.PageNum).Find(&result.Items).Error; err != nil {
			return fmt.Errorf("list AIBackends: %w", err)
		}

		return nil
	})
	if err != nil {
		return AIBackendPage{}, err
	}

	return result, nil
}
