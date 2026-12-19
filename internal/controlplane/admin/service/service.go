package service

import (
	"context"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/obsstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

// DiscoveryClient 抽象数据面私网探测通道（由数据面 edge 节点提供，控制面不直连私网上游）。
type DiscoveryClient interface {
	DiscoverModels(ctx context.Context, in *controlv1.DiscoverModelsRequest) (*controlv1.DiscoverModelsResponse, error)
	DiscoverTools(ctx context.Context, in *controlv1.DiscoverToolsRequest) (*controlv1.DiscoverToolsResponse, error)
}

// Deps 保存装配控制面业务服务所需的存储与协作者。
type Deps struct {
	Cluster   string
	Config    *configstore.Store
	Ops       *opsstore.Store
	Obs       *obsstore.Store
	Discovery DiscoveryClient
	ReadOnly  bool
}

// Set 聚合控制面 Admin API 全部业务服务，供 server 与 handler 装配使用。
type Set struct {
	Namespace    *Namespace
	Gateway      *CRUD[resource.Gateway]
	HTTPRoute    *CRUD[resource.HTTPRoute]
	Backend      *CRUD[resource.Backend]
	AIBackend    *AIBackend
	ModelRoute   *CRUD[resource.ModelRoute]
	MCPBackend   *MCPBackend
	MCPRoute     *CRUD[resource.MCPRoute]
	Credential   *Credential
	Consumer     *CRUD[resource.Consumer]
	ConsumerKey  *ConsumerKey
	AccountRule  *CRUD[resource.AccountRule]
	ModelPricing *CRUD[resource.ModelPricing]
	BudgetPolicy *CRUD[resource.BudgetPolicy]
	Security     *Security
	FinOps       *FinOps
	Account      *Account
	AccessLog    *AccessLog
}

// NewSet 按统一存储与依赖构建全部业务服务。
func NewSet(deps Deps) *Set {
	cluster := gateway.NormalizeCluster(deps.Cluster)
	cfg := deps.Config

	return &Set{
		Namespace:    NewNamespace(cfg, cluster, deps.ReadOnly),
		Gateway:      NewCRUD(newGatewayAdapter(cfg, cluster, deps.ReadOnly), ResourceGateway),
		HTTPRoute:    NewCRUD(newHTTPRouteAdapter(cfg, cluster, deps.ReadOnly), ResourceHTTPRoute),
		Backend:      NewCRUD(newBackendAdapter(cfg, cluster, deps.ReadOnly), ResourceBackend),
		AIBackend:    NewAIBackend(newAIBackendAdapter(cfg, cluster, deps.ReadOnly), cfg, cluster, deps.ReadOnly, deps.Discovery),
		ModelRoute:   NewCRUD(newModelRouteAdapter(cfg, cluster, deps.ReadOnly), ResourceModelRoute),
		MCPBackend:   NewMCPBackend(newMCPBackendAdapter(cfg, cluster, deps.ReadOnly), cfg, cluster, deps.ReadOnly, deps.Discovery),
		MCPRoute:     NewCRUD(newMCPRouteAdapter(cfg, cluster, deps.ReadOnly), ResourceMCPRoute),
		Credential:   NewCredential(cfg, cluster, deps.ReadOnly),
		Consumer:     NewCRUD(newConsumerAdapter(cfg, cluster, deps.ReadOnly), ResourceConsumer),
		ConsumerKey:  NewConsumerKey(cfg, cluster, deps.ReadOnly),
		AccountRule:  NewCRUD(newAccountRuleAdapter(cfg, cluster, deps.ReadOnly), ResourceAccountRule),
		ModelPricing: NewCRUD(newModelPricingAdapter(cfg, cluster, deps.ReadOnly), ResourceModelPricing),
		BudgetPolicy: NewCRUD(newBudgetPolicyAdapter(cfg, cluster, deps.ReadOnly), ResourceBudgetPolicy),
		Security:     NewSecurity(cfg, deps.Ops, cluster, deps.ReadOnly),
		FinOps:       NewFinOps(deps.Ops, cluster),
		Account:      NewAccount(deps.Ops),
		AccessLog:    NewAccessLog(deps.Obs),
	}
}
