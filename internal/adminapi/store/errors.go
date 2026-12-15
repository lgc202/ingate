package store

import "errors"

// 存储层返回的通用语义哨兵错误，由 service 层按业务场景转换为对外错误码。
var (
	ErrInvalid       = errors.New("invalid argument")
	ErrAlreadyExists = errors.New("already exists")
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrUnavailable   = errors.New("unavailable")
)
