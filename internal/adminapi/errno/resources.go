package errno

import "errors"

// Resource 保存单类资源的标准 CRUD 错误码，并将通用哨兵错误映射为对应的外部错误。
type Resource struct {
	InvalidArgument *Error
	AlreadyExists   *Error
	NotFound        *Error
	Conflict        *Error
}

var (
	Gateway = Resource{
		InvalidArgument: BadRequest("GATEWAY_INVALID_ARGUMENT", "网关参数不合法"),
		AlreadyExists:   Conflict("GATEWAY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("GATEWAY_NOT_FOUND", "网关不存在"),
		Conflict:        Conflict("GATEWAY_CONFLICT", "网关已被修改，请刷新后重试"),
	}
	Backend = Resource{
		InvalidArgument: BadRequest("BACKEND_INVALID_ARGUMENT", "后端资源参数不合法"),
		AlreadyExists:   Conflict("BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("BACKEND_NOT_FOUND", "后端资源不存在"),
		Conflict:        Conflict("BACKEND_CONFLICT", "后端资源已被修改，请刷新后重试"),
	}
	HTTPRoute = Resource{
		InvalidArgument: BadRequest("HTTP_ROUTE_INVALID_ARGUMENT", "路由参数不合法"),
		AlreadyExists:   Conflict("HTTP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("HTTP_ROUTE_NOT_FOUND", "路由不存在"),
		Conflict:        Conflict("HTTP_ROUTE_CONFLICT", "路由已被修改，请刷新后重试"),
	}
	AIBackend = Resource{
		InvalidArgument: BadRequest("AI_BACKEND_INVALID_ARGUMENT", "模型服务参数不合法"),
		AlreadyExists:   Conflict("AI_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("AI_BACKEND_NOT_FOUND", "模型服务不存在"),
		Conflict:        Conflict("AI_BACKEND_CONFLICT", "模型服务已被修改，请刷新后重试"),
	}
	ModelRoute = Resource{
		InvalidArgument: BadRequest("MODEL_ROUTE_INVALID_ARGUMENT", "模型路由参数不合法"),
		AlreadyExists:   Conflict("MODEL_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("MODEL_ROUTE_NOT_FOUND", "模型路由不存在"),
		Conflict:        Conflict("MODEL_ROUTE_CONFLICT", "模型路由已被修改，请刷新后重试"),
	}
	MCPBackend = Resource{
		InvalidArgument: BadRequest("MCP_BACKEND_INVALID_ARGUMENT", "MCP 服务参数不合法"),
		AlreadyExists:   Conflict("MCP_BACKEND_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("MCP_BACKEND_NOT_FOUND", "MCP 服务不存在"),
		Conflict:        Conflict("MCP_BACKEND_CONFLICT", "MCP 服务已被修改，请刷新后重试"),
	}
	MCPRoute = Resource{
		InvalidArgument: BadRequest("MCP_ROUTE_INVALID_ARGUMENT", "MCP 路由参数不合法"),
		AlreadyExists:   Conflict("MCP_ROUTE_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("MCP_ROUTE_NOT_FOUND", "MCP 路由不存在"),
		Conflict:        Conflict("MCP_ROUTE_CONFLICT", "MCP 路由已被修改，请刷新后重试"),
	}
	Consumer = Resource{
		InvalidArgument: BadRequest("CONSUMER_INVALID_ARGUMENT", "调用方参数不合法"),
		AlreadyExists:   Conflict("CONSUMER_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("CONSUMER_NOT_FOUND", "调用方不存在"),
		Conflict:        Conflict("CONSUMER_CONFLICT", "调用方已被修改，请刷新后重试"),
	}
	ConsumerKey = Resource{
		InvalidArgument: BadRequest("CONSUMER_KEY_INVALID_ARGUMENT", "调用密钥参数不合法"),
		AlreadyExists:   Conflict("CONSUMER_KEY_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("CONSUMER_KEY_NOT_FOUND", "调用密钥不存在"),
		Conflict:        Conflict("CONSUMER_KEY_CONFLICT", "调用密钥已被修改，请刷新后重试"),
	}
	Credential = Resource{
		InvalidArgument: BadRequest("CREDENTIAL_INVALID_ARGUMENT", "凭据参数不合法"),
		AlreadyExists:   Conflict("CREDENTIAL_ALREADY_EXISTS", "资源标识冲突，请重新创建"),
		NotFound:        NotFound("CREDENTIAL_NOT_FOUND", "凭据不存在"),
		Conflict:        Conflict("CREDENTIAL_CONFLICT", "凭据已被修改，请刷新后重试"),
	}
	Namespace = Resource{
		InvalidArgument: BadRequest("NAMESPACE_INVALID_ARGUMENT", "命名空间参数不合法"),
		AlreadyExists:   Conflict("NAMESPACE_ALREADY_EXISTS", "命名空间已存在"),
	}
)

// From 将通用哨兵错误映射为当前资源的对外错误码；err 为 nil 时返回 nil，未匹配项降级为 Fallback。
func (r Resource) From(err error) error {
	if err == nil {
		return nil
	}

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
