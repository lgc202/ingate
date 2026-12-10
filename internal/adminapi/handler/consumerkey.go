package handler

import (
	"context"
	"errors"
	"time"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	consumerkeyservice "github.com/lgc202/ingate/internal/adminapi/service/consumerkey"
)

const defaultConsumerKeyPageSize = 50

// ConsumerKeyHandler 适配下游调用密钥的 HTTP/gRPC 管理协议。
type ConsumerKeyHandler struct {
	adminv1.UnimplementedConsumerKeyServiceServer
	service *consumerkeyservice.Service
}

var (
	_ adminv1.ConsumerKeyServiceServer     = (*ConsumerKeyHandler)(nil)
	_ adminv1.ConsumerKeyServiceHTTPServer = (*ConsumerKeyHandler)(nil)
)

// NewConsumerKey 创建调用密钥协议入口。
func NewConsumerKey(service *consumerkeyservice.Service) *ConsumerKeyHandler {
	return &ConsumerKeyHandler{service: service}
}

// CreateConsumerKey 生成调用密钥，仅在本次响应中返回明文密钥。
func (h *ConsumerKeyHandler) CreateConsumerKey(
	ctx context.Context,
	req *adminv1.CreateConsumerKeyRequest,
) (*adminv1.CreateConsumerKeyReply, error) {
	expiresAt, err := timestampToTimePtr(req.GetExpiresAt())
	if err != nil {
		return nil, err
	}

	created, err := h.service.Create(ctx, consumerkeyservice.CreateParams{
		Namespace:    req.GetNamespace(),
		DisplayName:  req.GetDisplayName(),
		Disabled:     req.GetDisabled(),
		ConsumerName: req.GetConsumerName(),
		ExpiresAt:    expiresAt,
	})
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	if response, ok := kratoshttp.ResponseWriterFromServerContext(ctx); ok {
		response.Header().Set("Cache-Control", "no-store")
	}

	return &adminv1.CreateConsumerKeyReply{
		ConsumerKey:  consumerKeyToProto(created.ConsumerKey),
		PlaintextKey: created.PlaintextKey,
	}, nil
}

// GetConsumerKey 读取调用密钥元数据。
func (h *ConsumerKeyHandler) GetConsumerKey(
	ctx context.Context,
	req *adminv1.GetConsumerKeyRequest,
) (*adminv1.GetConsumerKeyReply, error) {
	key, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	return &adminv1.GetConsumerKeyReply{ConsumerKey: consumerKeyToProto(key)}, nil
}

// ListConsumerKeys 在协议边界补齐原生游标分页默认值。
func (h *ConsumerKeyHandler) ListConsumerKeys(
	ctx context.Context,
	req *adminv1.ListConsumerKeysRequest,
) (*adminv1.ListConsumerKeysReply, error) {
	params := consumerkeyservice.ListParams{
		Namespace:    req.GetNamespace(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		ConsumerName: req.GetConsumerName(),
	}
	if params.PageSize == 0 {
		params.PageSize = defaultConsumerKeyPageSize
	}

	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	keys := make([]*adminv1.ConsumerKey, len(page.Items))
	for i, key := range page.Items {
		keys[i] = consumerKeyToProto(key)
	}

	return &adminv1.ListConsumerKeysReply{
		ConsumerKeys:  keys,
		NextPageToken: page.NextPageToken,
	}, nil
}

// UpdateConsumerKey 完整替换可编辑字段。
func (h *ConsumerKeyHandler) UpdateConsumerKey(
	ctx context.Context,
	req *adminv1.UpdateConsumerKeyRequest,
) (*adminv1.UpdateConsumerKeyReply, error) {
	expiresAt, err := timestampToTimePtr(req.GetExpiresAt())
	if err != nil {
		return nil, err
	}

	updated, err := h.service.Update(ctx, consumerkeyservice.UpdateParams{
		Namespace:   req.GetNamespace(),
		Name:        req.GetName(),
		Version:     req.GetVersion(),
		DisplayName: req.GetDisplayName(),
		Disabled:    req.GetDisabled(),
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	return &adminv1.UpdateConsumerKeyReply{ConsumerKey: consumerKeyToProto(updated)}, nil
}

// DeleteConsumerKey 删除指定调用密钥。
func (h *ConsumerKeyHandler) DeleteConsumerKey(
	ctx context.Context,
	req *adminv1.DeleteConsumerKeyRequest,
) (*adminv1.DeleteConsumerKeyReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toConsumerKeyError(err)
	}

	return &adminv1.DeleteConsumerKeyReply{}, nil
}

func timestampToTimePtr(ts *timestamppb.Timestamp) (*time.Time, error) {
	if ts == nil {
		return nil, nil
	}

	if err := ts.CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	value := ts.AsTime().UTC()

	return &value, nil
}

func consumerKeyToProto(key repository.ConsumerKeyInfo) *adminv1.ConsumerKey {
	result := &adminv1.ConsumerKey{
		Namespace:    key.Namespace,
		Name:         key.Name,
		DisplayName:  key.DisplayName,
		KeyPrefix:    key.KeyPrefix,
		Disabled:     key.Disabled,
		ConsumerName: key.ConsumerName,
		CreateTime:   timestamppb.New(key.CreateTime),
		Version:      key.Version,
	}
	if key.ExpiresAt != nil {
		result.ExpiresAt = timestamppb.New(*key.ExpiresAt)
	}

	return result
}

func toConsumerKeyError(err error) error {
	switch {
	case errors.Is(err, consumerkeyservice.ErrInvalidArgument):
		return errno.ErrConsumerKeyInvalidArgument.WithCause(err)
	case errors.Is(err, consumerkeyservice.ErrAlreadyExists):
		return errno.ErrConsumerKeyAlreadyExists.WithCause(err)
	case errors.Is(err, consumerkeyservice.ErrConsumerNotFound):
		return errno.ErrConsumerNotFound.WithCause(err)
	case errors.Is(err, consumerkeyservice.ErrNotFound):
		return errno.ErrConsumerKeyNotFound.WithCause(err)
	case errors.Is(err, consumerkeyservice.ErrConflict):
		return errno.ErrConsumerKeyConflict.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
