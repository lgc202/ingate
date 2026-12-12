package upstream

import (
	"context"
	"errors"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

// CredentialSummary 描述上游服务关联凭据的展示与解析状态。
type CredentialSummary = repository.UpstreamCredentialSummary

// Summaries joins projected upstream references with network and credential summaries.
type Summaries struct {
	backends    *repository.Backend
	credentials *repository.Credential
}

// NewSummaries creates a summary reader shared by AI and MCP backends.
func NewSummaries(backends *repository.Backend, credentials *repository.Credential) Summaries {
	return Summaries{backends: backends, credentials: credentials}
}

// Get enriches a single item without listing unrelated namespace resources.
func (s Summaries) Get(
	ctx context.Context,
	namespace string,
	item *repository.UpstreamBackend,
	observe func(context.Context, string, string) (repository.UpstreamObservation, error),
) error {
	backends, err := s.backends.GetByNames(ctx, namespace, []string{item.BackendRef.Name})
	if err != nil {
		return err
	}

	item.Backend = backendSummary(backends, item.BackendRef.Name)
	if item.SecurityPolicy == nil {
		return nil
	}

	observation, err := observe(ctx, namespace, item.Name)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return err
	}

	var credential repository.CredentialInfo
	if name := credentialName(item.SecurityPolicy); name != "" {
		credential, err = s.credentials.Get(ctx, namespace, name)
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			return err
		}
	}

	item.CredentialSummary = credentialSummary(item.SecurityPolicy, observation, credential)

	return nil
}

// Batch performs at most one backend observation list and one credential metadata list per namespace.
func (s Summaries) Batch(
	ctx context.Context,
	namespace string,
	items []*repository.UpstreamBackend,
	observe func(context.Context, string) (map[string]repository.UpstreamObservation, error),
) error {
	names := make([]string, 0, len(items))
	var hasPolicy, hasCredential bool
	for _, item := range items {
		names = append(names, item.BackendRef.Name)
		hasPolicy = hasPolicy || item.SecurityPolicy != nil
		hasCredential = hasCredential || credentialName(item.SecurityPolicy) != ""
	}

	backends, err := s.backends.GetByNames(ctx, namespace, names)
	if err != nil {
		return err
	}

	var observations map[string]repository.UpstreamObservation
	if hasPolicy {
		observations, err = observe(ctx, namespace)
		if err != nil {
			return err
		}
	}

	var credentials map[string]repository.CredentialInfo
	if hasCredential {
		credentials, err = s.credentials.ListMetadataByName(ctx, namespace)
		if err != nil {
			return err
		}
	}

	for _, item := range items {
		item.Backend = backendSummary(backends, item.BackendRef.Name)
		item.CredentialSummary = credentialSummary(item.SecurityPolicy, observations[item.Name], credentials[credentialName(item.SecurityPolicy)])
	}

	return nil
}

func backendSummary(backends map[string]repository.BackendInfo, name string) *repository.BackendInfo {
	if backend, ok := backends[name]; ok {
		return &backend
	}

	return nil
}
