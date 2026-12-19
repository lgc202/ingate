package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

var (
	errBackendUnavailable    = errors.New("upstream network backend unavailable")
	errCredentialUnavailable = errors.New("upstream credential unavailable")
)

// DiscoveredModel 表示探测到的单个上游模型元数据。
type DiscoveredModel struct {
	ID      string
	OwnedBy string
}

func buildDiscoveryTarget(
	ctx context.Context,
	config *configstore.Store,
	cluster, namespace string,
	net resource.UpstreamNetwork,
	path string,
	auth *resource.UpstreamAuth,
) (*controlv1.UpstreamTarget, error) {
	if len(net.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: upstream has no endpoints", errBackendUnavailable)
	}

	ep := net.Endpoints[0]
	scheme := "http"
	var sni string
	if net.TLS != nil {
		scheme = "https"
		sni = net.EffectiveSNI()
	}

	target := &controlv1.UpstreamTarget{
		Scheme: scheme,
		Host:   ep.Address,
		Port:   ep.Port,
		Path:   path,
		Sni:    sni,
	}

	if auth != nil && auth.Credential != "" {
		cred, err := config.GetCredential(ctx, cluster, namespace, auth.Credential)
		if err != nil {
			if errors.Is(err, configstore.ErrNotFound) {
				return nil, fmt.Errorf("%w: credential not found", errCredentialUnavailable)
			}

			return nil, err
		}

		if cred.Type != resource.CredentialTypeAPIKey || cred.Payload == nil || strings.TrimSpace(cred.Payload.APIKey) == "" {
			return nil, fmt.Errorf("%w: credential is not a valid api_key", errCredentialUnavailable)
		}

		header := auth.Header
		if header == "" {
			header = "Authorization"
		}

		var prefix string
		if auth.Prefix != nil {
			prefix = *auth.Prefix
		}

		target.AuthHeader = header
		target.AuthValue = prefix + cred.Payload.APIKey
	}

	return target, nil
}

func buildInlineAPIKeyCredential(cluster, namespace, displayName, rawAPIKey string) (resource.Credential, error) {
	if err := resource.ValidateAPIKeyValue(rawAPIKey); err != nil {
		return resource.Credential{}, fmt.Errorf("%w: %w", errInvalidSpec, err)
	}

	credName, err := resolveResourceName("", ResourceCredential)
	if err != nil {
		return resource.Credential{}, err
	}

	cred := resource.Credential{
		Meta: resource.ResourceMeta{
			Cluster:   cluster,
			Namespace: namespace,
			Name:      credName,
		},
		DisplayName: displayName,
		Type:        resource.CredentialTypeAPIKey,
		KeyPrefix:   extractAPIKeyPrefix(rawAPIKey),
		Payload:     &resource.CredentialPayload{APIKey: rawAPIKey},
	}

	return cred, nil
}
