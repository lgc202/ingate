package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	credentialservice "github.com/lgc202/ingate/internal/adminapi/service/credential"
)

const defaultCredentialPageSize = 50

// CredentialHandler 适配凭据元数据与密钥写入的 HTTP/gRPC 协议。
type CredentialHandler struct {
	adminv1.UnimplementedCredentialServiceServer
	service *credentialservice.Service
}

var (
	_ adminv1.CredentialServiceServer     = (*CredentialHandler)(nil)
	_ adminv1.CredentialServiceHTTPServer = (*CredentialHandler)(nil)
)

// NewCredential 创建凭据协议入口。
func NewCredential(service *credentialservice.Service) *CredentialHandler {
	return &CredentialHandler{service: service}
}

// CreateCredential 创建凭据并返回服务端保存的元数据。
func (h *CredentialHandler) CreateCredential(
	ctx context.Context,
	req *adminv1.CreateCredentialRequest,
) (*adminv1.CreateCredentialReply, error) {
	created, err := h.service.Create(ctx, credentialservice.CreateParams{
		Namespace:   req.GetNamespace(),
		DisplayName: req.GetDisplayName(),
		APIKey:      req.GetApiKey(),
		TLS:         tlsCertificateFromProto(req.GetTlsCertificate()),
	})
	if err != nil {
		return nil, toCredentialError(err)
	}

	return &adminv1.CreateCredentialReply{Credential: credentialToProto(created)}, nil
}

// GetCredential 读取凭据元数据。
func (h *CredentialHandler) GetCredential(
	ctx context.Context,
	req *adminv1.GetCredentialRequest,
) (*adminv1.GetCredentialReply, error) {
	credential, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toCredentialError(err)
	}

	return &adminv1.GetCredentialReply{Credential: credentialToProto(credential)}, nil
}

// ListCredentials 在协议边界补齐原生分页默认值。
func (h *CredentialHandler) ListCredentials(
	ctx context.Context,
	req *adminv1.ListCredentialsRequest,
) (*adminv1.ListCredentialsReply, error) {
	params := credentialservice.ListParams{
		Type:      credentialTypeFromProto(req.GetType()),
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	}

	if params.PageSize == 0 {
		params.PageSize = defaultCredentialPageSize
	}

	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, toCredentialError(err)
	}

	credentials := make([]*adminv1.Credential, len(page.Items))
	for i, credential := range page.Items {
		credentials[i] = credentialToProto(credential)
	}

	return &adminv1.ListCredentialsReply{Credentials: credentials, NextPageToken: page.NextPageToken}, nil
}

// UpdateCredential 修改展示名称并可选替换密钥。
func (h *CredentialHandler) UpdateCredential(
	ctx context.Context,
	req *adminv1.UpdateCredentialRequest,
) (*adminv1.UpdateCredentialReply, error) {
	updated, err := h.service.Update(ctx, credentialservice.UpdateParams{
		Namespace:   req.GetNamespace(),
		Name:        req.GetName(),
		Version:     req.GetVersion(),
		DisplayName: req.GetDisplayName(),
		APIKey:      req.ApiKey,
		TLS:         tlsCertificateFromProto(req.GetTlsCertificate()),
	})
	if err != nil {
		return nil, toCredentialError(err)
	}

	return &adminv1.UpdateCredentialReply{Credential: credentialToProto(updated)}, nil
}

// DeleteCredential 删除指定凭据。
func (h *CredentialHandler) DeleteCredential(
	ctx context.Context,
	req *adminv1.DeleteCredentialRequest,
) (*adminv1.DeleteCredentialReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toCredentialError(err)
	}

	return &adminv1.DeleteCredentialReply{}, nil
}

func credentialTypeFromProto(kind adminv1.CredentialType) string {
	if kind == adminv1.CredentialType_CREDENTIAL_TYPE_TLS_CERTIFICATE {
		return repository.CredentialTypeTLS
	}

	return repository.CredentialTypeAPIKey
}

func credentialToProto(credential repository.CredentialInfo) *adminv1.Credential {
	kind := adminv1.CredentialType_CREDENTIAL_TYPE_API_KEY
	if credential.Type == repository.CredentialTypeTLS {
		kind = adminv1.CredentialType_CREDENTIAL_TYPE_TLS_CERTIFICATE
	}

	return &adminv1.Credential{
		Namespace:   credential.Namespace,
		Name:        credential.Name,
		DisplayName: credential.DisplayName,
		CreateTime:  timestamppb.New(credential.CreateTime),
		Version:     credential.Version,
		Type:        kind,
	}
}

func tlsCertificateFromProto(certificate *adminv1.TLSCertificate) *credentialservice.TLSCertificate {
	if certificate == nil {
		return nil
	}

	return &credentialservice.TLSCertificate{Certificate: certificate.GetCertificate(), PrivateKey: certificate.GetPrivateKey()}
}

func toCredentialError(err error) error {
	switch {
	case errors.Is(err, credentialservice.ErrInvalidArgument):
		return errno.ErrCredentialInvalidArgument.WithCause(err)
	case errors.Is(err, credentialservice.ErrAlreadyExists):
		return errno.ErrCredentialAlreadyExists.WithCause(err)
	case errors.Is(err, credentialservice.ErrNotFound):
		return errno.ErrCredentialNotFound.WithCause(err)
	case errors.Is(err, credentialservice.ErrConflict):
		return errno.ErrCredentialConflict.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
