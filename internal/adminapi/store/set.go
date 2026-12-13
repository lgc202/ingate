package store

import (
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Set 保存 Admin API 所需的全部持久化门面，供运行时装配与集成测试共用。
type Set struct {
	Gateways     *Gateway
	Backends     *Backend
	HTTPRoutes   *HTTPRoute
	AIBackends   *AIBackend
	ModelRoutes  *ModelRoute
	MCPBackends  *MCPBackend
	MCPRoutes    *MCPRoute
	Consumers    *Consumer
	ConsumerKeys *ConsumerKey
	Credentials  *Credential
	Namespaces   *Namespace
	Accounts     *Account
	Sessions     *Session
	AccessLogs   *AccessLog
}

// SetDeps 描述构造 Set 所需的底层客户端。
type SetDeps struct {
	Gateway    gatewayclient.GatewayV1alpha1Interface
	Core       coreclient.CoreV1Interface
	Metadata   metadata.Interface
	DB         *gorm.DB
	Projected  *mysql.Store
	Redis      goredis.UniversalClient
	AccessLogs AccessLogReader
}

// NewSet 按底层客户端一次性装配全部存储门面。
func NewSet(deps SetDeps) Set {
	var sessions *Session
	if deps.Redis != nil {
		sessions = NewSessions(deps.Redis)
	}

	var accounts *Account
	if deps.DB != nil {
		accounts = NewAccounts(deps.DB, sessions)
	}

	return Set{
		Gateways:     NewGateways(deps.Gateway, deps.Projected),
		Backends:     NewBackends(deps.Gateway, deps.Projected),
		HTTPRoutes:   NewHTTPRoutes(deps.Gateway, deps.Projected),
		AIBackends:   NewAIBackends(deps.Gateway, deps.Projected),
		ModelRoutes:  NewModelRoutes(deps.Gateway, deps.Projected),
		MCPBackends:  NewMCPBackends(deps.Gateway, deps.Projected),
		MCPRoutes:    NewMCPRoutes(deps.Gateway, deps.Projected),
		Consumers:    NewConsumers(deps.Gateway),
		ConsumerKeys: NewConsumerKeys(deps.Gateway),
		Credentials:  NewCredentials(deps.Core, deps.Metadata),
		Namespaces:   NewNamespaces(deps.Core),
		Accounts:     accounts,
		Sessions:     sessions,
		AccessLogs:   NewAccessLogs(deps.AccessLogs),
	}
}
