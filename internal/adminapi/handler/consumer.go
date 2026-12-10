package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	consumerservice "github.com/lgc202/ingate/internal/adminapi/service/consumer"
)

const defaultConsumerPageSize = 50

// ConsumerHandler 适配下游调用方的 HTTP/gRPC 管理协议。
type ConsumerHandler struct {
	adminv1.UnimplementedConsumerServiceServer
	service *consumerservice.Service
}

var (
	_ adminv1.ConsumerServiceServer     = (*ConsumerHandler)(nil)
	_ adminv1.ConsumerServiceHTTPServer = (*ConsumerHandler)(nil)
)

// NewConsumer 创建调用方协议入口。
func NewConsumer(service *consumerservice.Service) *ConsumerHandler {
	return &ConsumerHandler{service: service}
}

// CreateConsumer 创建调用方。
func (h *ConsumerHandler) CreateConsumer(
	ctx context.Context,
	req *adminv1.CreateConsumerRequest,
) (*adminv1.CreateConsumerReply, error) {
	created, err := h.service.Create(ctx, consumerservice.CreateParams{
		Namespace:   req.GetNamespace(),
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, toConsumerError(err)
	}

	return &adminv1.CreateConsumerReply{
		Consumer: consumerToProto(created),
	}, nil
}

// GetConsumer 读取调用方元数据。
func (h *ConsumerHandler) GetConsumer(
	ctx context.Context,
	req *adminv1.GetConsumerRequest,
) (*adminv1.GetConsumerReply, error) {
	consumer, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toConsumerError(err)
	}

	return &adminv1.GetConsumerReply{Consumer: consumerToProto(consumer)}, nil
}

// ListConsumers 在协议边界补齐原生游标分页默认值。
func (h *ConsumerHandler) ListConsumers(
	ctx context.Context,
	req *adminv1.ListConsumersRequest,
) (*adminv1.ListConsumersReply, error) {
	params := consumerservice.ListParams{
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	}
	if params.PageSize == 0 {
		params.PageSize = defaultConsumerPageSize
	}

	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, toConsumerError(err)
	}

	consumers := make([]*adminv1.Consumer, len(page.Items))
	for i, consumer := range page.Items {
		consumers[i] = consumerToProto(consumer)
	}

	return &adminv1.ListConsumersReply{
		Consumers:     consumers,
		NextPageToken: page.NextPageToken,
	}, nil
}

// UpdateConsumer 更新调用方展示名称。
func (h *ConsumerHandler) UpdateConsumer(
	ctx context.Context,
	req *adminv1.UpdateConsumerRequest,
) (*adminv1.UpdateConsumerReply, error) {
	updated, err := h.service.Update(ctx, consumerservice.UpdateParams{
		Namespace:   req.GetNamespace(),
		Name:        req.GetName(),
		Version:     req.GetVersion(),
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, toConsumerError(err)
	}

	return &adminv1.UpdateConsumerReply{Consumer: consumerToProto(updated)}, nil
}

// DeleteConsumer 删除指定调用方。
func (h *ConsumerHandler) DeleteConsumer(
	ctx context.Context,
	req *adminv1.DeleteConsumerRequest,
) (*adminv1.DeleteConsumerReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toConsumerError(err)
	}

	return &adminv1.DeleteConsumerReply{}, nil
}

func consumerToProto(consumer repository.ConsumerInfo) *adminv1.Consumer {
	return &adminv1.Consumer{
		Namespace:   consumer.Namespace,
		Name:        consumer.Name,
		DisplayName: consumer.DisplayName,
		CreateTime:  timestamppb.New(consumer.CreateTime),
		Version:     consumer.Version,
	}
}

func toConsumerError(err error) error {
	switch {
	case errors.Is(err, consumerservice.ErrInvalidArgument):
		return errno.ErrConsumerInvalidArgument.WithCause(err)
	case errors.Is(err, consumerservice.ErrAlreadyExists):
		return errno.ErrConsumerAlreadyExists.WithCause(err)
	case errors.Is(err, consumerservice.ErrNotFound):
		return errno.ErrConsumerNotFound.WithCause(err)
	case errors.Is(err, consumerservice.ErrConflict):
		return errno.ErrConsumerConflict.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
