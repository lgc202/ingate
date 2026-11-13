package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

var (
	// ErrBackendSecurityPolicyInvalidArgument 对应策略配置不合法。
	ErrBackendSecurityPolicyInvalidArgument = kratoserrors.BadRequest("BACKEND_SECURITY_POLICY_INVALID_ARGUMENT", "认证策略配置不合法")
	// ErrBackendSecurityPolicyAlreadyExists 对应生成的策略标识冲突。
	ErrBackendSecurityPolicyAlreadyExists = kratoserrors.Conflict("BACKEND_SECURITY_POLICY_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrBackendSecurityPolicyNotFound 对应指定策略不存在。
	ErrBackendSecurityPolicyNotFound = kratoserrors.NotFound("BACKEND_SECURITY_POLICY_NOT_FOUND", "认证策略不存在")
	// ErrBackendSecurityPolicyConflict 对应调用方读取的版本已失效。
	ErrBackendSecurityPolicyConflict = kratoserrors.Conflict("BACKEND_SECURITY_POLICY_CONFLICT", "认证策略已被修改，请刷新后重试")
)
