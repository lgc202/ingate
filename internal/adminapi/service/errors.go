package service

import (
	"errors"

	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

const metadataKeyResource = "resource"

// Resource 标识 Admin API 管理的资源类型，同时用于生成资源 ID 前缀与错误元数据。
type Resource string

const (
	ResourceNamespace   Resource = "namespace"
	ResourceGateway     Resource = "gateway"
	ResourceHTTPRoute   Resource = "httproute"
	ResourceBackend     Resource = "backend"
	ResourceAIBackend   Resource = "aibackend"
	ResourceModelRoute  Resource = "modelroute"
	ResourceMCPBackend  Resource = "mcpbackend"
	ResourceMCPRoute    Resource = "mcproute"
	ResourceCredential  Resource = "credential"
	ResourceConsumer    Resource = "consumer"
	ResourceConsumerKey Resource = "consumerkey"
)

// mapStoreError 将存储层通用哨兵错误映射为携带 resource 元数据的 errorsx 错误。
func mapStoreError(err error, resource Resource) error {
	if err == nil {
		return nil
	}

	name := string(resource)
	switch {
	case errors.Is(err, store.ErrInvalid):
		return errorsx.ErrInvalidArgument.WithMessage("invalid %s", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, store.ErrAlreadyExists):
		return errorsx.ErrAlreadyExists.WithMessage("%s already exists", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, store.ErrNotFound):
		return errorsx.ErrNotFound.WithMessage("%s not found", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	case errors.Is(err, store.ErrConflict):
		return errorsx.ErrConflict.WithMessage("%s version conflict", name).WithMetadata(metadataKeyResource, name).WithCause(err)
	default:
		return errorsx.FromError(err)
	}
}
