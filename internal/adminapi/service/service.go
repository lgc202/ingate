// Package service 实现 Admin API 的业务用例与编排逻辑，不依赖 Gin 传输层或数据库驱动。
package service

import (
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Set 聚合 Admin API 全部业务服务，供 server 与 handler 装配使用。
type Set struct {
	Namespace   *Namespace
	Gateway     *CRUD[gatewayv1alpha1.GatewaySpec, types.ListParams]
	HTTPRoute   *CRUD[gatewayv1alpha1.HTTPRouteSpec, types.RouteListParams]
	Backend     *CRUD[gatewayv1alpha1.BackendSpec, types.ListParams]
	AIBackend   *AIBackend
	ModelRoute  *CRUD[gatewayv1alpha1.ModelRouteSpec, types.RouteListParams]
	MCPBackend  *MCPBackend
	MCPRoute    *CRUD[gatewayv1alpha1.MCPRouteSpec, types.RouteListParams]
	Credential  *Credential
	Consumer    *CRUD[gatewayv1alpha1.ConsumerSpec, types.CursorParams]
	ConsumerKey *ConsumerKey
	Account     *Account
	AccessLog   *AccessLog
}

// NewSet 按统一存储集合构建全部业务服务。
func NewSet(stores store.Set) *Set {
	return &Set{
		Namespace:   NewNamespace(stores.Namespaces),
		Gateway:     NewCRUD[gatewayv1alpha1.GatewaySpec](stores.Gateways, ResourceGateway),
		HTTPRoute:   NewCRUD[gatewayv1alpha1.HTTPRouteSpec](stores.HTTPRoutes, ResourceHTTPRoute),
		Backend:     NewCRUD[gatewayv1alpha1.BackendSpec](stores.Backends, ResourceBackend),
		AIBackend:   NewAIBackend(stores.AIBackends, stores.Backends, stores.Credentials),
		ModelRoute:  NewCRUD[gatewayv1alpha1.ModelRouteSpec](stores.ModelRoutes, ResourceModelRoute),
		MCPBackend:  NewMCPBackend(stores.MCPBackends, stores.Backends, stores.Credentials),
		MCPRoute:    NewCRUD[gatewayv1alpha1.MCPRouteSpec](stores.MCPRoutes, ResourceMCPRoute),
		Credential:  NewCredential(stores.Credentials),
		Consumer:    NewCRUD[gatewayv1alpha1.ConsumerSpec](stores.Consumers, ResourceConsumer),
		ConsumerKey: NewConsumerKey(stores.ConsumerKeys, stores.Consumers),
		Account:     NewAccount(stores.Accounts, stores.Sessions),
		AccessLog:   NewAccessLog(stores.AccessLogs),
	}
}
