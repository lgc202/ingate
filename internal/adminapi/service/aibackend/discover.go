package aibackend

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

const (
	defaultSchemaPrefix    = "/v1"
	discoveryTimeout       = 8 * time.Second
	maxDiscoveryBodyBytes  = 2 << 20
	maxDiscoveredModelList = 2000
)

// DiscoveredModel 表示上游 OpenAI /models 接口返回的一条模型摘要。
type DiscoveredModel struct {
	ID      string
	OwnedBy string
}

type openAIModelListResponse struct {
	Data []struct {
		ID      string `json:"id"`
		OwnedBy string `json:"owned_by"`
	} `json:"data"`
}

// DiscoverModels 使用模型服务绑定的网络后端和上游凭据，实时请求一次上游 GET <prefix>/models。
// 探测结果仅返回给调用方用于界面选型，不持久化；凭据原文仅用于本次出站请求头，绝不返回或记录。
func (s *Service) DiscoverModels(
	ctx context.Context,
	namespace, name string,
) ([]DiscoveredModel, error) {
	aiBackend, err := s.aiBackends.Get(ctx, namespace, name)
	if err != nil {
		return nil, translateRepositoryError(err)
	}

	if s.backends == nil || aiBackend.BackendRef.Name == "" {
		return nil, fmt.Errorf("%w: missing network backend reference", ErrDiscoveryUnavailable)
	}

	backend, err := s.backends.Get(ctx, namespace, aiBackend.BackendRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
		}

		return nil, translateRepositoryError(err)
	}

	if len(backend.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend has no endpoints", ErrDiscoveryUnavailable)
	}

	apiKey, err := s.resolveUpstreamAPIKey(ctx, namespace, aiBackend.Name)
	if err != nil {
		return nil, err
	}

	request, tlsServerName, err := buildDiscoveryRequest(ctx, aiBackend, backend, apiKey)
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	client := s.newProbeClient(tlsServerName)
	resp, err := client.Do(request.WithContext(probeCtx))
	if err != nil {
		return nil, fmt.Errorf("%w: upstream request error", ErrDiscoveryFailed)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrDiscoveryAuthFailed, resp.StatusCode)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrDiscoveryFailed, resp.StatusCode)
	}

	return parseDiscoveredModels(resp.Body)
}

func (s *Service) resolveUpstreamAPIKey(ctx context.Context, namespace, aiBackendName string) (string, error) {
	if s.policies == nil || s.credentials == nil {
		return "", nil
	}

	matched, err := s.listPoliciesByTarget(ctx, namespace, map[string]struct{}{aiBackendName: {}})
	if err != nil {
		return "", translateRepositoryError(err)
	}

	policy, ok := matched[aiBackendName]
	if !ok || policy.Spec.APIKey == nil || policy.Spec.APIKey.SecretRef.Name == "" {
		return "", nil
	}

	apiKey, err := s.credentials.ReadAPIKey(ctx, namespace, policy.Spec.APIKey.SecretRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrInvalid) {
			return "", fmt.Errorf("%w: referenced credential is unavailable", ErrDiscoveryAuthFailed)
		}

		return "", translateRepositoryError(err)
	}

	return apiKey, nil
}

func (s *Service) newProbeClient(tlsServerName string) *http.Client {
	if s.probeClient != nil {
		return s.probeClient(tlsServerName)
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}
	if tlsServerName != "" {
		transport.TLSClientConfig = &tls.Config{
			ServerName: tlsServerName,
			MinVersion: tls.VersionTLS12,
		}
	}

	return &http.Client{
		Transport: transport,
		// 禁止跟随重定向，避免将上游 Bearer 凭据泄露给不受信任的重定向目标。
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func buildDiscoveryRequest(
	ctx context.Context,
	aiBackend repository.AIBackendInfo,
	backend repository.BackendInfo,
	apiKey string,
) (*http.Request, string, error) {
	endpoint := backend.Endpoints[0]
	scheme := "http"
	tlsServerName := ""
	if backend.TLS != nil {
		scheme = "https"
		tlsServerName = backend.TLS.SNI
	}

	prefix := strings.TrimSpace(aiBackend.Schema.Prefix)
	if prefix == "" {
		prefix = defaultSchemaPrefix
	}

	path, err := url.JoinPath("/", prefix, "models")
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid schema prefix", ErrDiscoveryFailed)
	}

	target := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port))),
		Path:   path,
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: build upstream request", ErrDiscoveryFailed)
	}

	if tlsServerName != "" {
		request.Host = tlsServerName
	}

	request.Header.Set("Accept", "application/json")
	if apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+apiKey)
	}

	return request, tlsServerName, nil
}

func parseDiscoveredModels(body io.Reader) ([]DiscoveredModel, error) {
	payload, err := io.ReadAll(io.LimitReader(body, maxDiscoveryBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read upstream response", ErrDiscoveryFailed)
	}

	if len(payload) > maxDiscoveryBodyBytes {
		return nil, fmt.Errorf("%w: upstream response too large", ErrDiscoveryFailed)
	}

	var parsed openAIModelListResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("%w: invalid upstream JSON response", ErrDiscoveryFailed)
	}

	seen := make(map[string]bool, len(parsed.Data))
	models := make([]DiscoveredModel, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}

		seen[id] = true
		models = append(models, DiscoveredModel{
			ID:      id,
			OwnedBy: strings.TrimSpace(item.OwnedBy),
		})
		if len(models) >= maxDiscoveredModelList {
			break
		}
	}

	slices.SortFunc(models, func(a, b DiscoveredModel) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return models, nil
}
