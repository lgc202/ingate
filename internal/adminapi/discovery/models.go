package discovery

import (
	"cmp"
	"context"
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

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const (
	defaultSchemaPrefix     = "/v1"
	defaultAnthropicVersion = "2023-06-01"
	modelDiscoveryTimeout   = 8 * time.Second
	maxModelDiscoveryBytes  = 2 << 20
	maxDiscoveredModels     = 2000
)

var (
	// ErrUnauthorized 表示上游拒绝了探测请求。
	ErrUnauthorized = errors.New("upstream denied discovery request")
	// ErrFailed 表示出站请求或响应未能完成探测。
	ErrFailed = errors.New("upstream discovery failed")
)

// Model 表示上游 /models 接口返回的一条模型摘要。
type Model struct {
	ID      string
	OwnedBy string
}

type modelListResponse struct {
	Data []struct {
		ID      string `json:"id"`
		OwnedBy string `json:"owned_by"`
	} `json:"data"`
}

// DiscoverModels 通过 Backend 的首个端点读取上游模型目录（兼容 OpenAI 与 Anthropic）。调用方须先确认存在端点。
func DiscoverModels(
	ctx context.Context,
	schema gatewayv1alpha1.APISchema,
	backend gatewayv1alpha1.BackendSpec,
	authHeader, authValue string,
) ([]Model, error) {
	probeCtx, cancel := context.WithTimeout(ctx, modelDiscoveryTimeout)
	defer cancel()

	request, err := buildModelDiscoveryRequest(probeCtx, schema, backend, authHeader, authValue)
	if err != nil {
		return nil, err
	}

	client := newHTTPClient(backend.TLS, maxModelDiscoveryBytes)
	resp, err := client.Do(request)
	if err != nil {
		if probeCtx.Err() != nil {
			return nil, probeCtx.Err()
		}

		return nil, fmt.Errorf("%w: upstream request: %s", ErrFailed, errorDetail(err))
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrUnauthorized, resp.StatusCode)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrFailed, resp.StatusCode)
	}

	models, err := parseDiscoveredModels(resp.Body)
	if err != nil {
		if probeCtx.Err() != nil {
			return nil, probeCtx.Err()
		}

		return nil, err
	}

	return models, nil
}

func buildModelDiscoveryRequest(
	ctx context.Context,
	schema gatewayv1alpha1.APISchema,
	backend gatewayv1alpha1.BackendSpec,
	authHeader, authValue string,
) (*http.Request, error) {
	endpoint := backend.Endpoints[0]
	scheme := "http"
	if backend.TLS != nil {
		scheme = "https"
	}

	prefix := strings.TrimSpace(schema.Prefix)
	if prefix == "" {
		prefix = defaultSchemaPrefix
	}

	path, err := url.JoinPath("/", prefix, "models")
	if err != nil {
		return nil, fmt.Errorf("%w: invalid schema prefix", ErrFailed)
	}

	target := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port))),
		Path:   path,
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build upstream request", ErrFailed)
	}

	request.Header.Set("Accept", "application/json")
	if schema.Name == gatewayv1alpha1.APISchemaAnthropic {
		request.Header.Set("anthropic-version", defaultAnthropicVersion)
	}

	if authHeader != "" {
		request.Header.Set(authHeader, authValue)
	}

	return request, nil
}

func parseDiscoveredModels(body io.Reader) ([]Model, error) {
	payload, err := io.ReadAll(body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, fmt.Errorf("%w: upstream response too large", ErrFailed)
		}

		return nil, fmt.Errorf("%w: read upstream response: %s", ErrFailed, errorDetail(err))
	}

	var parsed modelListResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("%w: invalid upstream JSON response: %s", ErrFailed, errorDetail(err))
	}

	seen := make(map[string]bool, len(parsed.Data))
	models := make([]Model, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}

		seen[id] = true
		models = append(models, Model{
			ID:      id,
			OwnedBy: strings.TrimSpace(item.OwnedBy),
		})
		if len(models) >= maxDiscoveredModels {
			break
		}
	}

	slices.SortFunc(models, func(a, b Model) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return models, nil
}
