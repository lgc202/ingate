package mysql

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/types"
)

// Backend 对应 MySQL backends 表及其 Endpoint 集合。
type Backend struct {
	ID          uint64              `gorm:"column:id;primaryKey;autoIncrement"`
	Namespace   string              `gorm:"column:namespace"`
	Name        string              `gorm:"column:name"`
	DisplayName string              `gorm:"column:display_name"`
	TLS         *BackendTLSSettings `gorm:"column:tls;serializer:json"`
	Version     string              `gorm:"column:version"`
	CreatedAt   time.Time           `gorm:"column:created_at;autoCreateTime:false"`
	UpdatedAt   time.Time           `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
	Endpoints   []BackendEndpoint   `gorm:"-"`
}

// BackendTLSSettings 保存查询投影的 TLS 配置；空指针表示明文 HTTP。
type BackendTLSSettings struct {
	SNI                     string `json:"sni"`
	WellKnownCACertificates string `json:"wellKnownCACertificates"`
}

// BackendEndpoint 对应 MySQL backend_endpoints 表中的一个后端端点。
type BackendEndpoint struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	BackendID uint64 `gorm:"column:backend_id"`
	Address   string `gorm:"column:address"`
	Port      uint16 `gorm:"column:port"`
	Weight    int32  `gorm:"column:weight"`
}

// BackendPage 保存一次列表查询的结果和总数。
type BackendPage struct {
	Items      []Backend
	TotalCount int64
}

// TableName 返回 Backend 使用的数据库表名。
func (Backend) TableName() string { return "backends" }

// TableName 返回 BackendEndpoint 使用的数据库表名。
func (BackendEndpoint) TableName() string { return "backend_endpoints" }

// UpsertBackend 在一个事务内更新 Backend 及其 Endpoint 集合。
func (s *Store) UpsertBackend(ctx context.Context, backend Backend) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		id, err := upsertBackendRow(tx, backend)
		if err != nil {
			return err
		}

		if err := tx.Where("backend_id = ?", id).Delete(&BackendEndpoint{}).Error; err != nil {
			return fmt.Errorf("delete backend endpoints: %w", err)
		}

		endpoints := make([]BackendEndpoint, len(backend.Endpoints))
		for i, endpoint := range backend.Endpoints {
			endpoints[i] = BackendEndpoint{
				BackendID: id,
				Address:   endpoint.Address,
				Port:      endpoint.Port,
				Weight:    endpoint.Weight,
			}
		}

		if len(endpoints) == 0 {
			return nil
		}

		if err := tx.Create(&endpoints).Error; err != nil {
			return fmt.Errorf("insert backend endpoints: %w", err)
		}

		return nil
	})
}

// DeleteBackend 删除 Backend 及其 Endpoint；不存在时不报错。
func (s *Store) DeleteBackend(ctx context.Context, namespace, name string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var backend Backend
		err := tx.Select("id").Where("namespace = ? AND name = ?", namespace, name).Take(&backend).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("get backend: %w", err)
		}

		if err := tx.Where("backend_id = ?", backend.ID).Delete(&BackendEndpoint{}).Error; err != nil {
			return fmt.Errorf("delete backend endpoints: %w", err)
		}

		if err := tx.Delete(&backend).Error; err != nil {
			return fmt.Errorf("delete backend: %w", err)
		}

		return nil
	})
}

// ListBackendKeys 返回所有已投影对象的空间和名称，供启动对账使用。
func (s *Store) ListBackendKeys(ctx context.Context) ([]types.NamespacedName, error) {
	var keys []types.NamespacedName
	query := s.db.WithContext(ctx).Model(&Backend{}).
		Select("namespace", "name").Order("namespace, name")
	if err := query.Find(&keys).Error; err != nil {
		return nil, fmt.Errorf("list Backend keys: %w", err)
	}

	return keys, nil
}

// GetBackend 在同一个只读事务中读取 Backend 和 Endpoint。
func (s *Store) GetBackend(ctx context.Context, namespace, name string) (Backend, error) {
	var backend Backend
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		err := tx.Where("namespace = ? AND name = ?", namespace, name).Take(&backend).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		if err != nil {
			return fmt.Errorf("get backend: %w", err)
		}

		endpointQuery := tx.Where("backend_id = ?", backend.ID).Order("address, port")
		if err := endpointQuery.Find(&backend.Endpoints).Error; err != nil {
			return fmt.Errorf("get backend endpoints: %w", err)
		}

		return nil
	})
	if err != nil {
		return Backend{}, err
	}

	return backend, nil
}

// ListBackends 在指定命名空间内按名称分页读取 Backend 与 Endpoint。
func (s *Store) ListBackends(ctx context.Context, params ResourceListParams) (BackendPage, error) {
	var result BackendPage
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		query := filterDisplayName(
			tx.Model(&Backend{}).Where("namespace = ?", params.Namespace),
			params.DisplayName,
		)
		if err := query.Count(&result.TotalCount).Error; err != nil {
			return fmt.Errorf("count backends: %w", err)
		}

		backendQuery := page(query.Order("name"), params.PageSize, params.PageNum)
		if err := backendQuery.Find(&result.Items).Error; err != nil {
			return fmt.Errorf("list backends: %w", err)
		}

		if len(result.Items) == 0 {
			return nil
		}

		return loadBackendEndpoints(tx, result.Items)
	})
	if err != nil {
		return BackendPage{}, err
	}

	return result, nil
}

// GetBackendsByNames 在同一只读事务中按名称批量读取指定命名空间的 Backend 及其 Endpoint。
func (s *Store) GetBackendsByNames(
	ctx context.Context,
	namespace string,
	names []string,
) (map[string]Backend, error) {
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if name != "" {
			unique = append(unique, name)
		}
	}

	if len(unique) == 0 {
		return map[string]Backend{}, nil
	}

	slices.Sort(unique)
	unique = slices.Compact(unique)

	var items []Backend
	err := s.readOnlyTransaction(ctx, func(tx *gorm.DB) error {
		if err := tx.Where("namespace = ? AND name IN ?", namespace, unique).Order("name").Find(&items).Error; err != nil {
			return fmt.Errorf("list backends by names: %w", err)
		}

		if len(items) == 0 {
			return nil
		}

		return loadBackendEndpoints(tx, items)
	})
	if err != nil {
		return nil, err
	}

	result := make(map[string]Backend, len(items))
	for _, item := range items {
		result[item.Name] = item
	}

	return result, nil
}

func loadBackendEndpoints(tx *gorm.DB, items []Backend) error {
	ids := make([]uint64, len(items))
	indexes := make(map[uint64]int, len(items))
	for i, backend := range items {
		ids[i] = backend.ID
		indexes[backend.ID] = i
	}

	var endpoints []BackendEndpoint
	endpointQuery := tx.Where("backend_id IN ?", ids).Order("backend_id, address, port")
	if err := endpointQuery.Find(&endpoints).Error; err != nil {
		return fmt.Errorf("list backend endpoints: %w", err)
	}

	for _, endpoint := range endpoints {
		i := indexes[endpoint.BackendID]
		items[i].Endpoints = append(items[i].Endpoints, endpoint)
	}

	return nil
}

func upsertBackendRow(tx *gorm.DB, backend Backend) (uint64, error) {
	var row Backend
	err := tx.Select("id").
		Where("namespace = ? AND name = ?", backend.Namespace, backend.Name).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = Backend{
			Namespace:   backend.Namespace,
			Name:        backend.Name,
			DisplayName: backend.DisplayName,
			TLS:         backend.TLS,
			Version:     backend.Version,
			CreatedAt:   backend.CreatedAt,
		}
		if err := tx.Create(&row).Error; err != nil {
			return 0, fmt.Errorf("create backend: %w", err)
		}

		return row.ID, nil
	}

	if err != nil {
		return 0, fmt.Errorf("get backend: %w", err)
	}

	// 显式选择 TLS，保证主动删除时将旧投影清空，而不是跳过零值。
	if err := tx.Model(&row).Select("display_name", "tls", "version", "created_at").Updates(&backend).Error; err != nil {
		return 0, fmt.Errorf("update backend: %w", err)
	}

	return row.ID, nil
}
