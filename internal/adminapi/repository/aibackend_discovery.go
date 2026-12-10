package repository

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

	"github.com/lgc202/ingate/internal/adminapi/repository/upstreamhttp"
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

var (
	// ErrDiscoveryUnauthorized 表示上游拒绝了探测请求。
	ErrDiscoveryUnauthorized = errors.New("upstream denied discovery request")
	// ErrDiscoveryFailed 表示出站请求或响应未能完成探测。
	ErrDiscoveryFailed = errors.New("upstream discovery failed")
)

// DiscoverModels 通过 Backend 的首个端点读取 OpenAI 模型目录。调用方须先确认存在端点。
func DiscoverModels(
	ctx context.Context,
	schema gatewayv1alpha1.APISchema,
	backend gatewayv1alpha1.BackendSpec,
	authHeader, authValue string,
) ([]DiscoveredModel, error) {
	probeCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	request, err := buildDiscoveryRequest(probeCtx, schema, backend, authHeader, authValue)
	if err != nil {
		return nil, err
	}

	client := upstreamhttp.NewClient(backend.TLS, maxDiscoveryBodyBytes)
	resp, err := client.Do(request)
	if err != nil {
		if probeCtx.Err() != nil {
			return nil, probeCtx.Err()
		}

		return nil, fmt.Errorf("%w: upstream request: %s", ErrDiscoveryFailed, upstreamhttp.ErrorDetail(err))
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: upstream returned status %d", ErrDiscoveryUnauthorized, resp.StatusCode)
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

	return models, nil
}

func buildDiscoveryRequest(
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
		return nil, fmt.Errorf("%w: invalid schema prefix", ErrDiscoveryFailed)
	}

	target := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port))),
		Path:   path,
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build upstream request", ErrDiscoveryFailed)
	}

	request.Header.Set("Accept", "application/json")
	if authHeader != "" {
		request.Header.Set(authHeader, authValue)
	}

	return request, nil
}

func parseDiscoveredModels(body io.Reader) ([]DiscoveredModel, error) {
	payload, err := io.ReadAll(body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return nil, fmt.Errorf("%w: upstream response too large", ErrDiscoveryFailed)
		}

		return nil, fmt.Errorf("%w: read upstream response: %s", ErrDiscoveryFailed, upstreamhttp.ErrorDetail(err))
	}

	var parsed openAIModelListResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("%w: invalid upstream JSON response: %s", ErrDiscoveryFailed, upstreamhttp.ErrorDetail(err))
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
