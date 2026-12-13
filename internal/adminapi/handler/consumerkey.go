package handler

import (
	"context"
	"errors"
	"time"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

type consumerKeyHandler struct {
	adminv1.UnimplementedConsumerKeyServiceServer
	service *service.ConsumerKey
}

func (h *consumerKeyHandler) CreateConsumerKey(
	ctx context.Context,
	req *adminv1.CreateConsumerKeyRequest,
) (*adminv1.CreateConsumerKeyReply, error) {
	expiresAt, err := timestampToTimePtr(req.GetExpiresAt())
	if err != nil {
		return nil, err
	}

	created, err := h.service.Create(ctx, service.ConsumerKeyCreateParams{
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

func (h *consumerKeyHandler) GetConsumerKey(
	ctx context.Context,
	req *adminv1.GetConsumerKeyRequest,
) (*adminv1.GetConsumerKeyReply, error) {
	key, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	return &adminv1.GetConsumerKeyReply{ConsumerKey: consumerKeyToProto(key)}, nil
}

func (h *consumerKeyHandler) ListConsumerKeys(
	ctx context.Context,
	req *adminv1.ListConsumerKeysRequest,
) (*adminv1.ListConsumerKeysReply, error) {
	page, err := h.service.List(ctx, types.ConsumerKeyListParams{
		Namespace:    req.GetNamespace(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		ConsumerName: req.GetConsumerName(),
	})
	if err != nil {
		return nil, toConsumerKeyError(err)
	}

	keys := make([]*adminv1.ConsumerKey, len(page.Items))
	for i, key := range page.Items {
		keys[i] = consumerKeyToProto(key)
	}

	return &adminv1.ListConsumerKeysReply{ConsumerKeys: keys, NextPageToken: page.NextPageToken}, nil
}

func (h *consumerKeyHandler) UpdateConsumerKey(
	ctx context.Context,
	req *adminv1.UpdateConsumerKeyRequest,
) (*adminv1.UpdateConsumerKeyReply, error) {
	expiresAt, err := timestampToTimePtr(req.GetExpiresAt())
	if err != nil {
		return nil, err
	}

	updated, err := h.service.Update(ctx, service.ConsumerKeyUpdateParams{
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

func (h *consumerKeyHandler) DeleteConsumerKey(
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
		return nil, errno.InvalidArgument.WithCause(err)
	}

	value := ts.AsTime().UTC()

	return &value, nil
}

func consumerKeyToProto(key types.ConsumerKey) *adminv1.ConsumerKey {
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
	if errors.Is(err, service.ErrConsumerNotFound) {
		return errno.Consumer.NotFound.WithCause(err)
	}

	return errno.ConsumerKey.From(err)
}
