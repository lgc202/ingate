package errno

import (
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	Gateway = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("GATEWAY_INVALID_ARGUMENT", "网关参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("GATEWAY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("GATEWAY_NOT_FOUND", "网关不存在"),
		Conflict:        kratoserrors.Conflict("GATEWAY_CONFLICT", "网关已被修改，请刷新后重试"),
	}
	Backend = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("BACKEND_INVALID_ARGUMENT", "后端资源参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("BACKEND_NOT_FOUND", "后端资源不存在"),
		Conflict:        kratoserrors.Conflict("BACKEND_CONFLICT", "后端资源已被修改，请刷新后重试"),
	}
	HTTPRoute = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("HTTP_ROUTE_INVALID_ARGUMENT", "路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("HTTP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("HTTP_ROUTE_NOT_FOUND", "路由不存在"),
		Conflict:        kratoserrors.Conflict("HTTP_ROUTE_CONFLICT", "路由已被修改，请刷新后重试"),
	}
	AIBackend = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("AI_BACKEND_INVALID_ARGUMENT", "模型服务参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("AI_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("AI_BACKEND_NOT_FOUND", "模型服务不存在"),
		Conflict:        kratoserrors.Conflict("AI_BACKEND_CONFLICT", "模型服务已被修改，请刷新后重试"),
	}
	ModelRoute = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("MODEL_ROUTE_INVALID_ARGUMENT", "模型路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MODEL_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MODEL_ROUTE_NOT_FOUND", "模型路由不存在"),
		Conflict:        kratoserrors.Conflict("MODEL_ROUTE_CONFLICT", "模型路由已被修改，请刷新后重试"),
	}
	MCPBackend = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("MCP_BACKEND_INVALID_ARGUMENT", "MCP 服务参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MCP_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MCP_BACKEND_NOT_FOUND", "MCP 服务不存在"),
		Conflict:        kratoserrors.Conflict("MCP_BACKEND_CONFLICT", "MCP 服务已被修改，请刷新后重试"),
	}
	MCPRoute = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("MCP_ROUTE_INVALID_ARGUMENT", "MCP 路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MCP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MCP_ROUTE_NOT_FOUND", "MCP 路由不存在"),
		Conflict:        kratoserrors.Conflict("MCP_ROUTE_CONFLICT", "MCP 路由已被修改，请刷新后重试"),
	}
	Consumer = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("CONSUMER_INVALID_ARGUMENT", "调用方参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CONSUMER_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CONSUMER_NOT_FOUND", "调用方不存在"),
		Conflict:        kratoserrors.Conflict("CONSUMER_CONFLICT", "调用方已被修改，请刷新后重试"),
	}
	ConsumerKey = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("CONSUMER_KEY_INVALID_ARGUMENT", "调用密钥参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CONSUMER_KEY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CONSUMER_KEY_NOT_FOUND", "调用密钥不存在"),
		Conflict:        kratoserrors.Conflict("CONSUMER_KEY_CONFLICT", "调用密钥已被修改，请刷新后重试"),
	}
	Credential = ResourceErrors{
		InvalidArgument: kratoserrors.BadRequest("CREDENTIAL_INVALID_ARGUMENT", "凭据参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CREDENTIAL_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CREDENTIAL_NOT_FOUND", "凭据不存在"),
		Conflict:        kratoserrors.Conflict("CREDENTIAL_CONFLICT", "凭据已被修改，请刷新后重试"),
	}
)

var (
	// ErrAIBackendDiscoveryUnavailable 对应模型服务缺少有效上游连接无法探测的公开结果。
	ErrAIBackendDiscoveryUnavailable = kratoserrors.BadRequest("AI_BACKEND_DISCOVERY_UNAVAILABLE", "模型服务未绑定可用的网络后端或节点，无法拉取上游模型列表")
	// ErrAIBackendDiscoveryAuthFailed 对应凭据不可用或上游拒绝凭据导致探测失败的公开结果。
	ErrAIBackendDiscoveryAuthFailed = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "上游鉴权失败，请检查模型服务绑定的上游 API Key")
	// ErrAIBackendDiscoveryFailed 对应上游 /models 探测失败的公开结果。
	ErrAIBackendDiscoveryFailed = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "拉取上游模型列表失败，请确认上游服务支持 OpenAI /models 接口且网络可达")

	// ErrMCPBackendDiscoveryUnavailable 对应网络配置不可用。
	ErrMCPBackendDiscoveryUnavailable = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务缺少可用的网络后端，无法加载工具目录")
	// ErrMCPBackendDiscoveryCredentialUnavailable 对应已配置的上游凭据不可用。
	ErrMCPBackendDiscoveryCredentialUnavailable = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务绑定的上游凭据不可用，无法加载工具目录")
	// ErrMCPBackendDiscoveryFailed 对应上游工具目录探测失败。
	ErrMCPBackendDiscoveryFailed = kratoserrors.New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "无法加载工具目录，请检查目标服务和上游 MCP 路径")
	// ErrCredentialInvalidArgument 对应凭据参数不合法。
	ErrCredentialInvalidArgument = Credential.InvalidArgument
	// ErrCredentialAlreadyExists 对应生成的技术标识冲突。
	ErrCredentialAlreadyExists = Credential.AlreadyExists
	// ErrCredentialNotFound 对应凭据不存在。
	ErrCredentialNotFound = Credential.NotFound
	// ErrCredentialConflict 对应凭据已被修改。
	ErrCredentialConflict = Credential.Conflict

	// ErrAccessLogUnavailable 表示当前部署未启用访问日志查询。
	ErrAccessLogUnavailable = kratoserrors.ServiceUnavailable("ACCESS_LOG_UNAVAILABLE", "访问日志查询未配置")
	// ErrBrowserRequestForbidden 表示浏览器凭据来源、CSRF 头或凭据组合不符合传输契约。
	ErrBrowserRequestForbidden = kratoserrors.Forbidden("AUTH_BROWSER_ORIGIN", "浏览器请求来源不被允许")
	// ErrAuthInvalidCredentials 不区分账户不存在和密码错误。
	ErrAuthInvalidCredentials = kratoserrors.Unauthorized("AUTH_INVALID_CREDENTIALS", "用户名或密码错误")
	// ErrAuthSessionRequired 表示凭证缺失、过期或已经撤销。
	ErrAuthSessionRequired = kratoserrors.Unauthorized("AUTH_SESSION_REQUIRED", "请先登录")
	// ErrAuthUnavailable 表示认证依赖不可用，不把故障伪装成凭证错误。
	ErrAuthUnavailable = kratoserrors.ServiceUnavailable("AUTH_UNAVAILABLE", "认证服务暂时不可用")
	// ErrCurrentPasswordInvalid 表示改密时提供的当前密码错误。
	ErrCurrentPasswordInvalid = kratoserrors.BadRequest("CURRENT_PASSWORD_INVALID", "当前密码错误")
	// ErrPasswordUnchanged 表示新旧密码相同。
	ErrPasswordUnchanged = kratoserrors.BadRequest("PASSWORD_UNCHANGED", "新密码不能与当前密码相同")
	// ErrNamespaceInvalidArgument 对应命名空间参数不合法。
	ErrNamespaceInvalidArgument = kratoserrors.BadRequest("NAMESPACE_INVALID_ARGUMENT", "命名空间参数不合法")
	// ErrNamespaceAlreadyExists 对应同名命名空间已存在。
	ErrNamespaceAlreadyExists = kratoserrors.Conflict("NAMESPACE_ALREADY_EXISTS", "命名空间已存在")
)
