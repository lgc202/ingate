package service

import "time"

const (
	defaultPageSize = 20
	maxPageSize     = 200
)

// Page 保存统一页码分页结果。
type Page[T any] struct {
	Items    []T
	Total    int64
	Page     int
	PageSize int
}

// ListParams 统一承载所有 PostgreSQL 声明式与治理集合的分页与过滤条件。
type ListParams struct {
	Namespace string
	Query     string
	Page      int
	PageSize  int
	Gateway   string
	Backend   string
	Consumer  string
	Type      string
}

// AccountInfo 表示已认证管理员账户的业务元数据。
type AccountInfo struct {
	ID             uint64
	Username       string
	PasswordHash   string
	SessionVersion uint64
}

// APIAsset 描述由 analyzer 聚类并持久化于 opsstore 的 API 资产视图。
type APIAsset struct {
	Cluster        string
	Namespace      string
	Host           string
	Method         string
	PathTemplate   string
	SampleCount    int64
	ErrorCount     int64
	SuspectedLogin bool
	SuggestedRule  string
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
}

// AccountProfile 描述业务账号流量画像视图（含实时关联 configstore.blocked_accounts 的封禁状态）。
type AccountProfile struct {
	Cluster       string
	Namespace     string
	Principal     string
	TotalRequests int64
	ErrorRequests int64
	Blocked       bool
	LastPath      string
	LastSeenAt    time.Time
}

// WithDefaultPagination 补齐默认页码与页大小并钳位上限。
func (p ListParams) WithDefaultPagination() ListParams {
	if p.Page <= 0 {
		p.Page = 1
	}

	if p.PageSize <= 0 {
		p.PageSize = defaultPageSize
	}

	if p.PageSize > maxPageSize {
		p.PageSize = maxPageSize
	}

	return p
}
