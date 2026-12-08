package errno

import (
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	// ErrMCPBackendInvalidArgument 对应MCP 服务参数不合法的公开结果。
	ErrMCPBackendInvalidArgument = kratoserrors.BadRequest("MCP_BACKEND_INVALID_ARGUMENT", "MCP 服务参数不合法")
	// ErrMCPBackendAlreadyExists 对应资源标识冲突，请重新创建的公开结果。
	ErrMCPBackendAlreadyExists = kratoserrors.Conflict("MCP_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrMCPBackendNotFound 对应MCP 服务不存在的公开结果。
	ErrMCPBackendNotFound = kratoserrors.NotFound("MCP_BACKEND_NOT_FOUND", "MCP 服务不存在")
	// ErrMCPBackendConflict 对应MCP 服务已被修改，请刷新后重试的公开结果。
	ErrMCPBackendConflict = kratoserrors.Conflict("MCP_BACKEND_CONFLICT", "MCP 服务已被修改，请刷新后重试")
	// ErrMCPBackendDiscoveryUnavailable 对应网络配置不可用。
	ErrMCPBackendDiscoveryUnavailable = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务缺少可用的网络后端，无法加载工具目录")
	// ErrMCPBackendDiscoveryCredentialUnavailable 对应已配置的上游凭据不可用。
	ErrMCPBackendDiscoveryCredentialUnavailable = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务绑定的上游凭据不可用，无法加载工具目录")
	// ErrMCPBackendDiscoveryFailed 对应上游工具目录探测失败。
	ErrMCPBackendDiscoveryFailed = kratoserrors.New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "无法加载工具目录，请检查目标服务和上游 MCP 路径")
)
