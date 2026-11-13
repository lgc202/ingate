package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

var (
	// ErrCredentialInvalidArgument 对应凭据参数不合法。
	ErrCredentialInvalidArgument = kratoserrors.BadRequest("CREDENTIAL_INVALID_ARGUMENT", "凭据参数不合法")
	// ErrCredentialAlreadyExists 对应生成的技术标识冲突。
	ErrCredentialAlreadyExists = kratoserrors.Conflict("CREDENTIAL_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrCredentialNotFound 对应凭据不存在。
	ErrCredentialNotFound = kratoserrors.NotFound("CREDENTIAL_NOT_FOUND", "凭据不存在")
	// ErrCredentialConflict 对应凭据已被修改。
	ErrCredentialConflict = kratoserrors.Conflict("CREDENTIAL_CONFLICT", "凭据已被修改，请刷新后重试")
)
