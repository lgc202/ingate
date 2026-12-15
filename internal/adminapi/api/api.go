// Package api 定义 Admin API 对外的 HTTP Request / Response 契约类型。
//
// 本包只承载传输层 JSON / Query 结构体与绑定校验标签，不包含业务逻辑、Gin 依赖或存储模型。
package api

// EmptyResponse 表示无正文载荷的成功响应，序列化为 `{}`。
type EmptyResponse struct{}

// HealthResponse 描述服务存活探针响应体。
type HealthResponse struct {
	Status string `json:"status"`
}

// PageQuery 定义页码分页与展示名称筛选查询参数。
type PageQuery struct {
	PageSize    int32  `form:"pageSize" binding:"min=0,max=200"`
	PageNum     int32  `form:"pageNum" binding:"min=0,max=10000"`
	DisplayName string `form:"displayName"`
}

// RoutePageQuery 定义路由列表的页码分页与多条件筛选查询参数。
type RoutePageQuery struct {
	PageQuery
	GatewayName string `form:"gatewayName"`
	BackendName string `form:"backendName"`
}

// CursorQuery 定义游标分页查询参数。
type CursorQuery struct {
	PageSize  int32  `form:"pageSize" binding:"min=0,max=200"`
	PageToken string `form:"pageToken"`
}

// UpstreamGetQuery 定义上游服务详情查询参数。
type UpstreamGetQuery struct {
	IncludeSummary bool `form:"includeSummary"`
}

// UpstreamListQuery 定义上游服务列表查询参数。
type UpstreamListQuery struct {
	PageQuery
	IncludeSummary bool `form:"includeSummary"`
}

// UpstreamCredentialSummary 描述上游凭据的展示与解析状态摘要。
type UpstreamCredentialSummary struct {
	CredentialName        string `json:"credentialName"`
	CredentialDisplayName string `json:"credentialDisplayName"`
	Status                string `json:"status"`
}
