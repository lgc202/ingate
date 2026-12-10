// Package mysql 保存声明式资源的 MySQL 查询投影。
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/apimachinery/pkg/types"
)

// ErrNotFound 表示查询模型中不存在指定资源。
var ErrNotFound = errors.New("resource not found")

// Store 使用注入的 GORM 客户端读写资源查询投影。
// 客户端的初始化与连接池关闭由组件运行入口负责。
type Store struct {
	db *gorm.DB
}

// ResourceListParams 限定一个命名空间内的分页与展示名称筛选。
type ResourceListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
}

// Page 保存当前页和应用相同筛选条件的总数。
type Page[T any] struct {
	Items      []T
	TotalCount int64
}

// RouteParent 保存路由 JSON 中的 Gateway 引用。
type RouteParent struct {
	Name        string `json:"name"`
	SectionName string `json:"sectionName,omitempty"`
}

// RouteListParams 限定单个命名空间内的路由筛选条件和分页。
type RouteListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

type projectionRow interface {
	TableName() string
}

// New 使用已构造的 GORM 客户端创建业务 Store，不取得连接池的关闭责任。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// readOnlyTransaction 让相关查询读取同一个可重复读视图。
func (s *Store) readOnlyTransaction(ctx context.Context, query func(*gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(query, &sql.TxOptions{
		ReadOnly:  true,
		Isolation: sql.LevelRepeatableRead,
	})
}

func page(db *gorm.DB, size, number int32) *gorm.DB {
	return db.Offset(int(int64(number-1) * int64(size))).Limit(int(size))
}

func filterDisplayName(db *gorm.DB, name string) *gorm.DB {
	if name == "" {
		return db
	}

	// 显式使用 ! 转义，避免依赖 MySQL 的反斜杠 SQL 模式。
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(name)

	return db.Where("display_name LIKE ? ESCAPE '!'", "%"+escaped+"%")
}

// upsert uses the unique (namespace, name) key. For projections with child rows,
// the caller keeps the acquired parent lock until the children are replaced.
func upsert[T projectionRow](db *gorm.DB, row *T, columns ...string) error {
	updates := clause.AssignmentColumns(columns)
	updates = append(updates, clause.Assignment{
		Column: clause.Column{Name: "updated_at"},
		Value:  gorm.Expr("UTC_TIMESTAMP(6)"),
	})

	err := db.Omit("id").Clauses(clause.OnConflict{DoUpdates: updates}).Create(row).Error
	if err != nil {
		return fmt.Errorf("upsert %s projection: %w", (*row).TableName(), err)
	}

	return nil
}

func listKeys[T projectionRow](db *gorm.DB) ([]types.NamespacedName, error) {
	var row T
	var keys []types.NamespacedName
	query := db.Model(&row).Select("namespace", "name").Order("namespace, name")
	if err := query.Find(&keys).Error; err != nil {
		return nil, fmt.Errorf("list %s projection keys: %w", row.TableName(), err)
	}

	return keys, nil
}

func deleteByKey[T projectionRow](db *gorm.DB, namespace, name string) error {
	var row T
	if err := db.Where("namespace = ? AND name = ?", namespace, name).Delete(&row).Error; err != nil {
		return fmt.Errorf("delete %s projection: %w", row.TableName(), err)
	}

	return nil
}

func getByKey[T projectionRow](db *gorm.DB, namespace, name string) (T, error) {
	var row, zero T
	err := db.Where("namespace = ? AND name = ?", namespace, name).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return zero, fmt.Errorf("%w: %w", ErrNotFound, err)
	}

	if err != nil {
		return zero, fmt.Errorf("get %s projection: %w", row.TableName(), err)
	}

	return row, nil
}
