package handler

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	resourcecrud "github.com/lgc202/ingate/internal/adminapi/service/resource"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// ConsumerHandler 适配下游调用方的 HTTP/gRPC 管理协议。
type ConsumerHandler struct {
	adminv1.UnimplementedConsumerServiceServer
	service *resourcecrud.CRUD[gatewayv1alpha1.ConsumerSpec, resourcecrud.ConsumerListParams]
}

var (
	_ adminv1.ConsumerServiceServer     = (*ConsumerHandler)(nil)
	_ adminv1.ConsumerServiceHTTPServer = (*ConsumerHandler)(nil)
)

// NewConsumer 创建调用方协议入口。
func NewConsumer(service *resourcecrud.CRUD[gatewayv1alpha1.ConsumerSpec, resourcecrud.ConsumerListParams]) *ConsumerHandler {
	return &ConsumerHandler{service: service}
}

// CreateConsumer 创建调用方。
func (h *ConsumerHandler) CreateConsumer(
	ctx context.Context,
	req *adminv1.CreateConsumerRequest,
) (*adminv1.CreateConsumerReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.ConsumerSpec{
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, errno.Consumer.From(err)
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
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.GetConsumerReply{Consumer: consumerToProto(consumer)}, nil
}

// ListConsumers 在协议边界补齐原生游标分页默认值。
func (h *ConsumerHandler) ListConsumers(
	ctx context.Context,
	req *adminv1.ListConsumersRequest,
) (*adminv1.ListConsumersReply, error) {
	params := resourcecrud.ConsumerListParams{
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	}
	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, errno.Consumer.From(err)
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
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.ConsumerSpec{
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.UpdateConsumerReply{Consumer: consumerToProto(updated)}, nil
}

// DeleteConsumer 删除指定调用方。
func (h *ConsumerHandler) DeleteConsumer(
	ctx context.Context,
	req *adminv1.DeleteConsumerRequest,
) (*adminv1.DeleteConsumerReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.Consumer.From(err)
	}

	return &adminv1.DeleteConsumerReply{}, nil
}

func consumerToProto(consumer resourcecrud.Resource[gatewayv1alpha1.ConsumerSpec]) *adminv1.Consumer {
	return &adminv1.Consumer{
		Namespace:   consumer.Namespace,
		Name:        consumer.Name,
		DisplayName: consumer.Spec.DisplayName,
		CreateTime:  timestamppb.New(consumer.CreateTime),
		Version:     consumer.Version,
	}
}
