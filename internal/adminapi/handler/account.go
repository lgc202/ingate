package handler

import (
	"context"
	"errors"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

type accountHandler struct {
	adminv1.UnimplementedAccountServiceServer
	service *service.Account
}

func (h *accountHandler) Login(ctx context.Context, req *adminv1.LoginRequest) (*adminv1.LoginReply, error) {
	result, err := h.service.Login(ctx, req.GetUsername(), req.GetPassword())
	if err != nil {
		return nil, toAccountError(err)
	}

	if response, ok := kratoshttp.ResponseWriterFromServerContext(ctx); ok {
		response.Header().Set("Cache-Control", "no-store")
	}

	return &adminv1.LoginReply{
		SessionToken: result.Token,
		ExpireTime:   timestamppb.New(result.ExpireTime),
		Account:      accountToProto(result.Account),
	}, nil
}

func (h *accountHandler) Logout(ctx context.Context, _ *adminv1.LogoutRequest) (*adminv1.LogoutReply, error) {
	session, ok := service.SessionFromContext(ctx)
	if !ok {
		return nil, toAccountError(service.ErrSessionRequired)
	}

	if err := h.service.Logout(ctx, session.ID); err != nil {
		return nil, toAccountError(err)
	}

	return &adminv1.LogoutReply{}, nil
}

func (h *accountHandler) GetCurrentAccount(
	ctx context.Context,
	_ *adminv1.GetCurrentAccountRequest,
) (*adminv1.GetCurrentAccountReply, error) {
	session, ok := service.SessionFromContext(ctx)
	if !ok {
		return nil, toAccountError(service.ErrSessionRequired)
	}

	account, err := h.service.Get(ctx, session.AccountID)
	if err != nil {
		return nil, toAccountError(err)
	}

	return &adminv1.GetCurrentAccountReply{Account: accountToProto(account)}, nil
}

func (h *accountHandler) ChangePassword(
	ctx context.Context,
	req *adminv1.ChangePasswordRequest,
) (*adminv1.ChangePasswordReply, error) {
	session, ok := service.SessionFromContext(ctx)
	if !ok {
		return nil, toAccountError(service.ErrSessionRequired)
	}

	err := h.service.ChangePassword(ctx, session.AccountID, req.GetCurrentPassword(), req.GetNewPassword())
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			return nil, errno.CurrentPasswordInvalid.WithCause(err)
		}

		return nil, toAccountError(err)
	}

	return &adminv1.ChangePasswordReply{}, nil
}

func accountToProto(account types.Account) *adminv1.Account {
	return &adminv1.Account{Id: account.ID, Username: account.Username}
}

func toAccountError(err error) error {
	switch {
	case errors.Is(err, service.ErrInvalidCredentials):
		return errno.AuthInvalidCredentials.WithCause(err)
	case errors.Is(err, service.ErrPasswordUnchanged):
		return errno.PasswordUnchanged.WithCause(err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return errno.Fallback(err)
	case errors.Is(err, service.ErrSessionRequired):
		return errno.AuthSessionRequired.WithCause(err)
	case errors.Is(err, service.ErrAuthUnavailable):
		return errno.AuthUnavailable.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
