// Package handler 实现 Admin API 的 Gin 业务处理器与路由注册。
package handler

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
)

func toListParams(namespace string, q api.PageQuery) service.ListParams {
	return service.ListParams{
		Namespace: namespace,
		Query:     q.Q,
		Page:      q.Page,
		PageSize:  q.PageSize,
	}
}

func toRouteListParams(namespace string, q api.RoutePageQuery) service.ListParams {
	return service.ListParams{
		Namespace: namespace,
		Query:     q.Q,
		Page:      q.Page,
		PageSize:  q.PageSize,
		Gateway:   q.Gateway,
		Backend:   q.Backend,
	}
}

func timePtr(ts time.Time) *time.Time {
	if ts.IsZero() {
		return nil
	}

	utc := ts.UTC()

	return &utc
}
