package discovery

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lgc202/ingate/internal/pkg/version"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

const (
	mcpDiscoveryTimeout = 4 * time.Second
	maxMCPResponseBytes = 1 << 20
	maxMCPPages         = 64
	maxMCPToolNames     = 2000
	mcpProtocolVersion  = "2026-07-28"
)

type mcpCatalogTransport struct {
	http.RoundTripper
	authHeader string
	authValue  string
	// SDK 尝试旧版握手时，会用后一次错误覆盖 server/discover 的失败。
	failure atomic.Pointer[string]
}

// DiscoverMCPTools 通过 Backend 的首个端点读取 MCP 工具名称。调用方须先确认存在端点。
func DiscoverMCPTools(
	ctx context.Context,
	backend gatewayv1alpha1.BackendSpec,
	path, authHeader, authValue string,
) ([]string, error) {
	target, err := url.Parse(path)
	if err != nil {
		return nil, err
	}

	endpoint := backend.Endpoints[0]
	target.Host = net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port)))
	target.Scheme = "http"
	if backend.TLS != nil {
		target.Scheme = "https"
	}

	httpClient := newHTTPClient(backend.TLS, maxMCPResponseBytes)
	catalog := &mcpCatalogTransport{
		RoundTripper: httpClient.Transport,
		authHeader:   authHeader,
		authValue:    authValue,
	}
	httpClient.Transport = catalog

	probeCtx, cancel := context.WithTimeout(ctx, mcpDiscoveryTimeout)
	defer cancel()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "ingate-admin-api", Version: version.Get().String()},
		&mcpsdk.ClientOptions{
			Capabilities:   &mcpsdk.ClientCapabilities{},
			MultiRoundTrip: &mcpsdk.MultiRoundTripOptions{Disabled: true},
		},
	)

	session, err := client.Connect(probeCtx, &mcpsdk.StreamableClientTransport{
		Endpoint:             target.String(),
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         maxMCPResponseBytes,
		HTTPClient:           httpClient,
	}, &mcpsdk.ClientSessionOptions{ProtocolVersion: mcpProtocolVersion})
	if err != nil {
		return nil, wrapMCPDiscoveryError(probeCtx, "connect to MCP server", err, catalog.failure.Load())
	}

	defer func() { _ = session.Close() }()

	if caps := session.InitializeResult().Capabilities; caps == nil || caps.Tools == nil {
		return nil, nil
	}

	return listMCPToolNames(probeCtx, session, catalog)
}

// RoundTrip 限定管理端探测的出站操作，并为允许的操作注入认证请求头。
func (t *mcpCatalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	method := req.Header.Get("Mcp-Method")
	postCatalog := req.Method == http.MethodPost && req.Header.Get("Mcp-Protocol-Version") == mcpProtocolVersion &&
		(method == "server/discover" || method == "tools/list")
	deleteSession := req.Method == http.MethodDelete && req.Header.Get("Mcp-Session-Id") != ""
	if !postCatalog && !deleteSession {
		return nil, errors.New("unsupported MCP catalog request")
	}

	if t.authHeader != "" {
		req = req.Clone(req.Context())
		req.Header.Set(t.authHeader, t.authValue)
	}

	response, err := t.RoundTripper.RoundTrip(req)
	if err != nil {
		t.failure.Store(new(errorDetail(err)))

		return nil, err
	}

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_ = response.Body.Close()
		detail := fmt.Sprintf("upstream returned HTTP status %d", response.StatusCode)
		t.failure.Store(&detail)

		return nil, errors.New(detail)
	}

	t.failure.Store(nil)

	return response, nil
}

func listMCPToolNames(ctx context.Context, session *mcpsdk.ClientSession, catalog *mcpCatalogTransport) ([]string, error) {
	var params mcpsdk.ListToolsParams
	names := make(map[string]struct{})
	for range maxMCPPages {
		page, err := session.ListTools(ctx, &params)
		if err != nil {
			return nil, wrapMCPDiscoveryError(ctx, "read MCP tools", err, catalog.failure.Load())
		}

		for _, tool := range page.Tools {
			if tool != nil && validation.ValidMCPToolName(tool.Name) {
				names[tool.Name] = struct{}{}
			}
		}

		if len(names) > maxMCPToolNames {
			return nil, errors.New("MCP tool catalog exceeds size limit")
		}

		if page.NextCursor == "" {
			return slices.Sorted(maps.Keys(names)), nil
		}

		params.Cursor = page.NextCursor
	}

	return nil, errors.New("MCP tool catalog exceeds page limit")
}

func wrapMCPDiscoveryError(ctx context.Context, stage string, err error, transportFailure *string) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", stage, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", stage, context.DeadlineExceeded)
	case ctx.Err() != nil:
		return fmt.Errorf("%s: %w", stage, ctx.Err())
	}

	if transportFailure != nil {
		return fmt.Errorf("%s: %s", stage, *transportFailure)
	}

	if rpcError, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return fmt.Errorf("%s: upstream returned JSON-RPC code %d", stage, rpcError.Code)
	}

	// SDK 展平了信封解码错误。只保留失败阶段，舍弃可能回显原文的细节。
	if detail := err.Error(); strings.Contains(detail, ": failed to decode response:") || strings.Contains(detail, ": failed to decode event:") {
		return fmt.Errorf("%s: decode upstream JSON-RPC message", stage)
	}

	return fmt.Errorf("%s: %s", stage, errorDetail(err))
}
