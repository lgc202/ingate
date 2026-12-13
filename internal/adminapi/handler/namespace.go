package handler

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

type namespaceHandler struct {
	adminv1.UnimplementedNamespaceServiceServer
	service *service.Namespace
}

func (h *namespaceHandler) CreateNamespace(
	ctx context.Context,
	req *adminv1.CreateNamespaceRequest,
) (*adminv1.CreateNamespaceReply, error) {
	created, err := h.service.Create(ctx, req.GetName())
	if err != nil {
		return nil, errno.Namespace.From(err)
	}

	return &adminv1.CreateNamespaceReply{Namespace: namespaceToProto(created)}, nil
}

func (h *namespaceHandler) ListNamespaces(
	ctx context.Context,
	req *adminv1.ListNamespacesRequest,
) (*adminv1.ListNamespacesReply, error) {
	page, err := h.service.List(ctx, types.CursorParams{
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	})
	if err != nil {
		return nil, errno.Namespace.From(err)
	}

	namespaces := make([]*adminv1.Namespace, len(page.Items))
	for i, item := range page.Items {
		namespaces[i] = namespaceToProto(item)
	}

	return &adminv1.ListNamespacesReply{Namespaces: namespaces, NextPageToken: page.NextPageToken}, nil
}

func namespaceToProto(namespace types.Namespace) *adminv1.Namespace {
	return &adminv1.Namespace{
		Name:       namespace.Name,
		Phase:      namespace.Phase,
		CreateTime: timestamppb.New(namespace.CreateTime),
		Version:    namespace.Version,
	}
}
