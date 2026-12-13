package handler

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

type credentialHandler struct {
	adminv1.UnimplementedCredentialServiceServer
	service *service.Credential
}

func (h *credentialHandler) CreateCredential(
	ctx context.Context,
	req *adminv1.CreateCredentialRequest,
) (*adminv1.CreateCredentialReply, error) {
	created, err := h.service.Create(ctx, service.CredentialCreateParams{
		Namespace:   req.GetNamespace(),
		DisplayName: req.GetDisplayName(),
		APIKey:      req.GetApiKey(),
		TLS:         tlsCertificateFromProto(req.GetTlsCertificate()),
	})
	if err != nil {
		return nil, errno.Credential.From(err)
	}

	return &adminv1.CreateCredentialReply{Credential: credentialToProto(created)}, nil
}

func (h *credentialHandler) GetCredential(
	ctx context.Context,
	req *adminv1.GetCredentialRequest,
) (*adminv1.GetCredentialReply, error) {
	credential, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.Credential.From(err)
	}

	return &adminv1.GetCredentialReply{Credential: credentialToProto(credential)}, nil
}

func (h *credentialHandler) ListCredentials(
	ctx context.Context,
	req *adminv1.ListCredentialsRequest,
) (*adminv1.ListCredentialsReply, error) {
	page, err := h.service.List(ctx, types.CredentialListParams{
		Type:      credentialTypeFromProto(req.GetType()),
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	})
	if err != nil {
		return nil, errno.Credential.From(err)
	}

	credentials := make([]*adminv1.Credential, len(page.Items))
	for i, credential := range page.Items {
		credentials[i] = credentialToProto(credential)
	}

	return &adminv1.ListCredentialsReply{Credentials: credentials, NextPageToken: page.NextPageToken}, nil
}

func (h *credentialHandler) UpdateCredential(
	ctx context.Context,
	req *adminv1.UpdateCredentialRequest,
) (*adminv1.UpdateCredentialReply, error) {
	updated, err := h.service.Update(ctx, service.CredentialUpdateParams{
		Namespace:   req.GetNamespace(),
		Name:        req.GetName(),
		Version:     req.GetVersion(),
		DisplayName: req.GetDisplayName(),
		APIKey:      req.ApiKey,
		TLS:         tlsCertificateFromProto(req.GetTlsCertificate()),
	})
	if err != nil {
		return nil, errno.Credential.From(err)
	}

	return &adminv1.UpdateCredentialReply{Credential: credentialToProto(updated)}, nil
}

func (h *credentialHandler) DeleteCredential(
	ctx context.Context,
	req *adminv1.DeleteCredentialRequest,
) (*adminv1.DeleteCredentialReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.Credential.From(err)
	}

	return &adminv1.DeleteCredentialReply{}, nil
}

func credentialTypeFromProto(kind adminv1.CredentialType) string {
	if kind == adminv1.CredentialType_CREDENTIAL_TYPE_TLS_CERTIFICATE {
		return types.CredentialTypeTLS
	}

	return types.CredentialTypeAPIKey
}

func credentialToProto(credential types.Credential) *adminv1.Credential {
	kind := adminv1.CredentialType_CREDENTIAL_TYPE_API_KEY
	if credential.Type == types.CredentialTypeTLS {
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

func tlsCertificateFromProto(certificate *adminv1.TLSCertificate) *service.TLSCertificate {
	if certificate == nil {
		return nil
	}

	return &service.TLSCertificate{Certificate: certificate.GetCertificate(), PrivateKey: certificate.GetPrivateKey()}
}
