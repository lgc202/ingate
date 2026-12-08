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
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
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
	aiBackend, err := s.aiBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, translateRepositoryError(err)
	}

	if !aiBackend.DeletionTimestamp.IsZero() || aiBackend.Spec.BackendRef.Name == "" {
		return nil, fmt.Errorf("%w: missing network backend reference", ErrDiscoveryUnavailable)
	}

	backend, err := s.backends.GetFromAPI(ctx, namespace, aiBackend.Spec.BackendRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
		}

		return nil, translateRepositoryError(err)
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend has no endpoints", ErrDiscoveryUnavailable)
	}

	auth, err := upstream.ResolveAuthentication(ctx, s.credentials, namespace, aiBackend.Spec.SecurityPolicy)
	if errors.Is(err, upstream.ErrCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	}

	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	request, tlsServerName, err := buildDiscoveryRequest(probeCtx, aiBackend.Spec.Schema, backend.Spec, auth)
	if err != nil {
		return nil, err
	}

	client := s.newProbeClient(tlsServerName)
	resp, err := client.Do(request)
	if err != nil {
		if probeCtx.Err() != nil {
			return nil, probeCtx.Err()
		}

		return nil, fmt.Errorf("%w: upstream request error", ErrDiscoveryFailed)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrDiscoveryAuthFailed, resp.StatusCode)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrDiscoveryFailed, resp.StatusCode)
	}

	models, err := parseDiscoveredModels(resp.Body)
	if err != nil {
		if probeCtx.Err() != nil {
			return nil, probeCtx.Err()
		}

		return nil, err
	}

	// 上游可控制模型标识和归属字段，过滤回显凭据的条目。
	return slices.DeleteFunc(models, func(model DiscoveredModel) bool {
		return auth.EchoesCredential(model.ID) || auth.EchoesCredential(model.OwnedBy)
	}), nil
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
	schema gatewayv1alpha1.APISchema,
	backend gatewayv1alpha1.BackendSpec,
	auth upstream.Authentication,
) (*http.Request, string, error) {
	endpoint := backend.Endpoints[0]
	scheme := "http"
	tlsServerName := ""
	if backend.TLS != nil {
		scheme = "https"
		tlsServerName = backend.TLS.SNI
	}

	prefix := strings.TrimSpace(schema.Prefix)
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
	if auth.Header != "" {
		request.Header.Set(auth.Header, auth.Value)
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
