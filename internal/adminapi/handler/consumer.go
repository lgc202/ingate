package handler

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type consumerHandler struct {
	adminv1.UnimplementedConsumerServiceServer
	service *service.CRUD[gatewayv1alpha1.ConsumerSpec, types.CursorParams]
}

func (h *consumerHandler) CreateConsumer(
	ctx context.Context,
	req *adminv1.CreateConsumerRequest,
) (*adminv1.CreateConsumerReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.ConsumerSpec{
		DisplayName: req.GetDisplayName(),
		RateLimit:   rateLimitFromProto(req.GetRateLimit()),
	})
	if err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.CreateConsumerReply{Consumer: consumerToProto(created)}, nil
}

func (h *consumerHandler) GetConsumer(
	ctx context.Context,
	req *adminv1.GetConsumerRequest,
) (*adminv1.GetConsumerReply, error) {
	consumer, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.GetConsumerReply{Consumer: consumerToProto(consumer)}, nil
}

func (h *consumerHandler) ListConsumers(
	ctx context.Context,
	req *adminv1.ListConsumersRequest,
) (*adminv1.ListConsumersReply, error) {
	page, err := h.service.List(ctx, types.CursorParams{
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	})
	if err != nil {
		return nil, errno.Consumer.From(err)
	}

	consumers := make([]*adminv1.Consumer, len(page.Items))
	for i, consumer := range page.Items {
		consumers[i] = consumerToProto(consumer)
	}

	return &adminv1.ListConsumersReply{Consumers: consumers, NextPageToken: page.NextPageToken}, nil
}

func (h *consumerHandler) UpdateConsumer(
	ctx context.Context,
	req *adminv1.UpdateConsumerRequest,
) (*adminv1.UpdateConsumerReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.ConsumerSpec{
		DisplayName: req.GetDisplayName(),
		RateLimit:   rateLimitFromProto(req.GetRateLimit()),
	})
	if err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.UpdateConsumerReply{Consumer: consumerToProto(updated)}, nil
}

func (h *consumerHandler) DeleteConsumer(
	ctx context.Context,
	req *adminv1.DeleteConsumerRequest,
) (*adminv1.DeleteConsumerReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.DeleteConsumerReply{}, nil
}

func consumerToProto(consumer types.Resource[gatewayv1alpha1.ConsumerSpec]) *adminv1.Consumer {
	return &adminv1.Consumer{
		Namespace:   consumer.Namespace,
		Name:        consumer.Name,
		DisplayName: consumer.Spec.DisplayName,
		CreateTime:  timestamppb.New(consumer.CreateTime),
		Version:     consumer.Version,
		RateLimit:   rateLimitToProto(consumer.Spec.RateLimit),
	}
}
