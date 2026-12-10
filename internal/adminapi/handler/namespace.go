package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	namespaceservice "github.com/lgc202/ingate/internal/adminapi/service/namespace"
)

const defaultNamespacePageSize = 50

// NamespaceHandler 适配原生 Namespace 的 HTTP 和 gRPC 协议入口。
type NamespaceHandler struct {
	adminv1.UnimplementedNamespaceServiceServer
	service *namespaceservice.Service
}

var (
	_ adminv1.NamespaceServiceServer     = (*NamespaceHandler)(nil)
	_ adminv1.NamespaceServiceHTTPServer = (*NamespaceHandler)(nil)
)

// NewNamespace 创建 Namespace 协议入口。
func NewNamespace(service *namespaceservice.Service) *NamespaceHandler {
	return &NamespaceHandler{service: service}
}

// CreateNamespace 创建新的命名空间并返回服务端保存的元数据。
func (h *NamespaceHandler) CreateNamespace(
	ctx context.Context,
	req *adminv1.CreateNamespaceRequest,
) (*adminv1.CreateNamespaceReply, error) {
	created, err := h.service.Create(ctx, namespaceservice.CreateParams{
		Name: req.GetName(),
	})
	if err != nil {
		return nil, toNamespaceError(err)
	}

	return &adminv1.CreateNamespaceReply{Namespace: namespaceToProto(created)}, nil
}

// ListNamespaces 在协议边界补齐原生分页默认值并列出命名空间。
func (h *NamespaceHandler) ListNamespaces(
	ctx context.Context,
	req *adminv1.ListNamespacesRequest,
) (*adminv1.ListNamespacesReply, error) {
	params := namespaceservice.ListParams{
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	}
	if params.PageSize == 0 {
		params.PageSize = defaultNamespacePageSize
	}

	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, toNamespaceError(err)
	}

	namespaces := make([]*adminv1.Namespace, len(page.Items))
	for i, item := range page.Items {
		namespaces[i] = namespaceToProto(item)
	}

	return &adminv1.ListNamespacesReply{Namespaces: namespaces, NextPageToken: page.NextPageToken}, nil
}

func namespaceToProto(namespace repository.NamespaceInfo) *adminv1.Namespace {
	return &adminv1.Namespace{
		Name:       namespace.Name,
		Phase:      namespace.Phase,
		CreateTime: timestamppb.New(namespace.CreateTime),
		Version:    namespace.Version,
	}
}

func toNamespaceError(err error) error {
	switch {
	case errors.Is(err, namespaceservice.ErrInvalidArgument):
		return errno.ErrNamespaceInvalidArgument.WithCause(err)
	case errors.Is(err, namespaceservice.ErrAlreadyExists):
		return errno.ErrNamespaceAlreadyExists.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
