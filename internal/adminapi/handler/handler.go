// Package handler 实现 Admin API 的 Gin 业务处理器与路由注册。
package handler

import (
	"time"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

func toListParams(namespace string, q api.PageQuery) types.ListParams {
	return types.ListParams{
		Namespace:   namespace,
		PageSize:    q.PageSize,
		PageNum:     q.PageNum,
		DisplayName: q.DisplayName,
	}
}

func toRouteListParams(namespace string, q api.RoutePageQuery) types.RouteListParams {
	return types.RouteListParams{
		Namespace:   namespace,
		PageSize:    q.PageSize,
		PageNum:     q.PageNum,
		DisplayName: q.DisplayName,
		GatewayName: q.GatewayName,
		BackendName: q.BackendName,
	}
}

func toCursorParams(namespace string, q api.CursorQuery) types.CursorParams {
	return types.CursorParams{
		Namespace: namespace,
		PageSize:  q.PageSize,
		PageToken: q.PageToken,
	}
}

func timePtr(ts time.Time) *time.Time {
	if ts.IsZero() {
		return nil
	}

	utc := ts.UTC()

	return &utc
}

func toCredentialSummary(summary *service.CredentialSummary) *api.UpstreamCredentialSummary {
	if summary == nil {
		return nil
	}

	return &api.UpstreamCredentialSummary{
		CredentialName:        summary.CredentialName,
		CredentialDisplayName: summary.CredentialDisplayName,
		Status:                string(summary.Status),
	}
}
