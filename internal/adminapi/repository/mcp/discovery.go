// Package mcp 通过已配置的 MCP 上游读取供授权使用的工具目录。
package mcp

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

	"github.com/lgc202/ingate/internal/adminapi/repository/upstreamhttp"
	"github.com/lgc202/ingate/internal/pkg/version"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

const (
	discoveryTimeout = 4 * time.Second
	maxResponseBytes = 1 << 20
	maxPages         = 64
	maxToolNames     = 2000
	protocolVersion  = "2026-07-28"
)

type catalogTransport struct {
	http.RoundTripper
	authHeader string
	authValue  string
	// SDK 尝试旧版握手时，会用后一次错误覆盖 server/discover 的失败。
	failure atomic.Pointer[string]
}

// DiscoverTools 从已选后端端点读取工具名称。endpoint 来自权威 Backend，path 来自 API Server 已校验的 MCPBackend。
func DiscoverTools(
	ctx context.Context,
	endpoint gatewayv1alpha1.Endpoint,
	tlsSettings *gatewayv1alpha1.BackendTLSSettings,
	path, authHeader, authValue string,
) ([]string, error) {
	target, err := url.Parse(path)
	if err != nil {
		return nil, err
	}

	target.Host = net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port)))
	target.Scheme = "http"
	if tlsSettings != nil {
		target.Scheme = "https"
	}

	httpClient := upstreamhttp.NewClient(tlsSettings, maxResponseBytes)
	transport := &catalogTransport{
		RoundTripper: httpClient.Transport,
		authHeader:   authHeader,
		authValue:    authValue,
	}
	httpClient.Transport = transport
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "ingate-admin-api", Version: version.Get().String()},
		&mcpsdk.ClientOptions{
			Capabilities:   &mcpsdk.ClientCapabilities{},
			MultiRoundTrip: &mcpsdk.MultiRoundTripOptions{Disabled: true},
		},
	)
	session, err := client.Connect(ctx, &mcpsdk.StreamableClientTransport{
		Endpoint:             target.String(),
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         maxResponseBytes,
		HTTPClient:           httpClient,
	}, &mcpsdk.ClientSessionOptions{ProtocolVersion: protocolVersion})
	if err != nil {
		return nil, wrapDiscoveryError(ctx, "connect to MCP server", err, transport.failure.Load())
	}

	defer func() { _ = session.Close() }()

	if caps := session.InitializeResult().Capabilities; caps == nil || caps.Tools == nil {
		return nil, nil
	}

	return listToolNames(ctx, session, transport)
}

// RoundTrip 限定管理端探测的出站操作，并为允许的操作注入认证请求头。
func (t *catalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	method := req.Header.Get("Mcp-Method")
	postCatalog := req.Method == http.MethodPost && req.Header.Get("Mcp-Protocol-Version") == protocolVersion &&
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
		t.failure.Store(new(upstreamhttp.ErrorDetail(err)))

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

func listToolNames(ctx context.Context, session *mcpsdk.ClientSession, transport *catalogTransport) ([]string, error) {
	var params mcpsdk.ListToolsParams
	names := make(map[string]struct{})
	for range maxPages {
		page, err := session.ListTools(ctx, &params)
		if err != nil {
			return nil, wrapDiscoveryError(ctx, "read MCP tools", err, transport.failure.Load())
		}

		for _, tool := range page.Tools {
			if tool != nil && validation.ValidMCPToolName(tool.Name) {
				names[tool.Name] = struct{}{}
			}
		}

		if len(names) > maxToolNames {
			return nil, errors.New("MCP tool catalog exceeds size limit")
		}

		if page.NextCursor == "" {
			return slices.Sorted(maps.Keys(names)), nil
		}

		params.Cursor = page.NextCursor
	}

	return nil, errors.New("MCP tool catalog exceeds page limit")
}

func wrapDiscoveryError(ctx context.Context, stage string, err error, transportFailure *string) error {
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

	return fmt.Errorf("%s: %s", stage, upstreamhttp.ErrorDetail(err))
}
