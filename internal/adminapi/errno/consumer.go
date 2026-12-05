package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

var (
	// ErrConsumerInvalidArgument 对应调用方参数不合法。
	ErrConsumerInvalidArgument = kratoserrors.BadRequest("CONSUMER_INVALID_ARGUMENT", "调用方参数不合法")
	// ErrConsumerAlreadyExists 对应生成的技术标识冲突。
	ErrConsumerAlreadyExists = kratoserrors.Conflict("CONSUMER_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrConsumerNotFound 对应调用方不存在。
	ErrConsumerNotFound = kratoserrors.NotFound("CONSUMER_NOT_FOUND", "调用方不存在")
	// ErrConsumerConflict 对应调用方已被修改。
	ErrConsumerConflict = kratoserrors.Conflict("CONSUMER_CONFLICT", "调用方已被修改，请刷新后重试")
)
