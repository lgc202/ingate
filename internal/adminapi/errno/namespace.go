package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

var (
	// ErrNamespaceInvalidArgument 对应命名空间参数不合法。
	ErrNamespaceInvalidArgument = kratoserrors.BadRequest("NAMESPACE_INVALID_ARGUMENT", "命名空间参数不合法")
	// ErrNamespaceAlreadyExists 对应同名命名空间已存在。
	ErrNamespaceAlreadyExists = kratoserrors.Conflict("NAMESPACE_ALREADY_EXISTS", "命名空间已存在")
)
