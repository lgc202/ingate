package errno

import kratoserrors "github.com/go-kratos/kratos/v3/errors"

var (
	// ErrConsumerKeyInvalidArgument 对应调用密钥参数不合法。
	ErrConsumerKeyInvalidArgument = kratoserrors.BadRequest("CONSUMER_KEY_INVALID_ARGUMENT", "调用密钥参数不合法")
	// ErrConsumerKeyAlreadyExists 对应生成的技术标识冲突。
	ErrConsumerKeyAlreadyExists = kratoserrors.Conflict("CONSUMER_KEY_ALREADY_EXISTS", "资源标识冲突，请重新创建")
	// ErrConsumerKeyNotFound 对应调用密钥不存在。
	ErrConsumerKeyNotFound = kratoserrors.NotFound("CONSUMER_KEY_NOT_FOUND", "调用密钥不存在")
	// ErrConsumerKeyConflict 对应调用密钥已被修改。
	ErrConsumerKeyConflict = kratoserrors.Conflict("CONSUMER_KEY_CONFLICT", "调用密钥已被修改，请刷新后重试")
)
