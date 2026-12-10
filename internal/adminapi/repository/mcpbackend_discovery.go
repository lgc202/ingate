package repository

import (
	"context"

	"github.com/lgc202/ingate/internal/adminapi/repository/mcp"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// DiscoverMCPTools 通过 Backend 的首个端点读取 MCP 工具目录。调用方须先确认存在端点。
func DiscoverMCPTools(
	ctx context.Context,
	backend *gatewayv1alpha1.Backend,
	path, authHeader, authValue string,
) ([]string, error) {
	return mcp.DiscoverTools(ctx, backend.Spec.Endpoints[0], backend.Spec.TLS, path, authHeader, authValue)
}
