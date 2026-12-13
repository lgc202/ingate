package errno

import (
	"errors"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

// Resource 保存单类资源的标准 CRUD 错误码，并将通用哨兵错误映射为对应的外部错误。
type Resource struct {
	InvalidArgument *kratoserrors.Error
	AlreadyExists   *kratoserrors.Error
	NotFound        *kratoserrors.Error
	Conflict        *kratoserrors.Error
}

var (
	Gateway = Resource{
		InvalidArgument: kratoserrors.BadRequest("GATEWAY_INVALID_ARGUMENT", "网关参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("GATEWAY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("GATEWAY_NOT_FOUND", "网关不存在"),
		Conflict:        kratoserrors.Conflict("GATEWAY_CONFLICT", "网关已被修改，请刷新后重试"),
	}
	Backend = Resource{
		InvalidArgument: kratoserrors.BadRequest("BACKEND_INVALID_ARGUMENT", "后端资源参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("BACKEND_NOT_FOUND", "后端资源不存在"),
		Conflict:        kratoserrors.Conflict("BACKEND_CONFLICT", "后端资源已被修改，请刷新后重试"),
	}
	HTTPRoute = Resource{
		InvalidArgument: kratoserrors.BadRequest("HTTP_ROUTE_INVALID_ARGUMENT", "路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("HTTP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("HTTP_ROUTE_NOT_FOUND", "路由不存在"),
		Conflict:        kratoserrors.Conflict("HTTP_ROUTE_CONFLICT", "路由已被修改，请刷新后重试"),
	}
	AIBackend = Resource{
		InvalidArgument: kratoserrors.BadRequest("AI_BACKEND_INVALID_ARGUMENT", "模型服务参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("AI_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("AI_BACKEND_NOT_FOUND", "模型服务不存在"),
		Conflict:        kratoserrors.Conflict("AI_BACKEND_CONFLICT", "模型服务已被修改，请刷新后重试"),
	}
	ModelRoute = Resource{
		InvalidArgument: kratoserrors.BadRequest("MODEL_ROUTE_INVALID_ARGUMENT", "模型路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MODEL_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MODEL_ROUTE_NOT_FOUND", "模型路由不存在"),
		Conflict:        kratoserrors.Conflict("MODEL_ROUTE_CONFLICT", "模型路由已被修改，请刷新后重试"),
	}
	MCPBackend = Resource{
		InvalidArgument: kratoserrors.BadRequest("MCP_BACKEND_INVALID_ARGUMENT", "MCP 服务参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MCP_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MCP_BACKEND_NOT_FOUND", "MCP 服务不存在"),
		Conflict:        kratoserrors.Conflict("MCP_BACKEND_CONFLICT", "MCP 服务已被修改，请刷新后重试"),
	}
	MCPRoute = Resource{
		InvalidArgument: kratoserrors.BadRequest("MCP_ROUTE_INVALID_ARGUMENT", "MCP 路由参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("MCP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("MCP_ROUTE_NOT_FOUND", "MCP 路由不存在"),
		Conflict:        kratoserrors.Conflict("MCP_ROUTE_CONFLICT", "MCP 路由已被修改，请刷新后重试"),
	}
	Consumer = Resource{
		InvalidArgument: kratoserrors.BadRequest("CONSUMER_INVALID_ARGUMENT", "调用方参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CONSUMER_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CONSUMER_NOT_FOUND", "调用方不存在"),
		Conflict:        kratoserrors.Conflict("CONSUMER_CONFLICT", "调用方已被修改，请刷新后重试"),
	}
	ConsumerKey = Resource{
		InvalidArgument: kratoserrors.BadRequest("CONSUMER_KEY_INVALID_ARGUMENT", "调用密钥参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CONSUMER_KEY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CONSUMER_KEY_NOT_FOUND", "调用密钥不存在"),
		Conflict:        kratoserrors.Conflict("CONSUMER_KEY_CONFLICT", "调用密钥已被修改，请刷新后重试"),
	}
	Credential = Resource{
		InvalidArgument: kratoserrors.BadRequest("CREDENTIAL_INVALID_ARGUMENT", "凭据参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("CREDENTIAL_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        kratoserrors.NotFound("CREDENTIAL_NOT_FOUND", "凭据不存在"),
		Conflict:        kratoserrors.Conflict("CREDENTIAL_CONFLICT", "凭据已被修改，请刷新后重试"),
	}
	Namespace = Resource{
		InvalidArgument: kratoserrors.BadRequest("NAMESPACE_INVALID_ARGUMENT", "命名空间参数不合法"),
		AlreadyExists:   kratoserrors.Conflict("NAMESPACE_ALREADY_EXISTS", "命名空间已存在"),
	}
)

// From 将通用哨兵错误映射为当前资源的对外错误码；未匹配项降级为 Fallback。
func (r Resource) From(err error) error {
	switch {
	case r.InvalidArgument != nil && errors.Is(err, ErrInvalid):
		return r.InvalidArgument.WithCause(err)
	case r.AlreadyExists != nil && errors.Is(err, ErrAlreadyExists):
		return r.AlreadyExists.WithCause(err)
	case r.NotFound != nil && errors.Is(err, ErrNotFound):
		return r.NotFound.WithCause(err)
	case r.Conflict != nil && errors.Is(err, ErrConflict):
		return r.Conflict.WithCause(err)
	default:
		return Fallback(err)
	}
}
