// Package store 封装 Admin API 对 API Server、PostgreSQL、Redis 和 ClickHouse 的持久化访问。
package store

import (
	goredis "github.com/redis/go-redis/v9"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"

	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Set 保存 Admin API 所需的全部持久化门面，供运行时装配与集成测试共用。
type Set struct {
	Gateway     *Gateway
	Backend     *Backend
	HTTPRoute   *HTTPRoute
	AIBackend   *AIBackend
	ModelRoute  *ModelRoute
	MCPBackend  *MCPBackend
	MCPRoute    *MCPRoute
	Consumer    *Consumer
	ConsumerKey *ConsumerKey
	Credential  *Credential
	Namespace   *Namespace
	Account     *Account
	Session     *Session
	AccessLog   *AccessLog
}

// SetDeps 描述构造 Set 所需的底层客户端。
type SetDeps struct {
	Gateway   gatewayclient.GatewayV1alpha1Interface
	Core      coreclient.CoreV1Interface
	Metadata  metadata.Interface
	DB        postgres.Pool
	Redis     goredis.UniversalClient
	AccessLog AccessLogReader
}

// NewSet 按底层客户端一次性装配全部存储门面。
func NewSet(deps SetDeps) Set {
	var session *Session
	if deps.Redis != nil {
		session = NewSession(deps.Redis)
	}

	var account *Account
	if deps.DB != nil {
		account = NewAccount(deps.DB, session)
	}

	return Set{
		Gateway:     NewGateway(deps.Gateway, deps.DB),
		Backend:     NewBackend(deps.Gateway, deps.DB),
		HTTPRoute:   NewHTTPRoute(deps.Gateway, deps.DB),
		AIBackend:   NewAIBackend(deps.Gateway, deps.DB),
		ModelRoute:  NewModelRoute(deps.Gateway, deps.DB),
		MCPBackend:  NewMCPBackend(deps.Gateway, deps.DB),
		MCPRoute:    NewMCPRoute(deps.Gateway, deps.DB),
		Consumer:    NewConsumer(deps.Gateway),
		ConsumerKey: NewConsumerKey(deps.Gateway),
		Credential:  NewCredential(deps.Core, deps.Metadata),
		Namespace:   NewNamespace(deps.Core),
		Account:     account,
		Session:     session,
		AccessLog:   NewAccessLog(deps.AccessLog),
	}
}
