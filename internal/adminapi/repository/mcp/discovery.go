// Package mcp 通过已配置的 MCP 上游读取供授权使用的工具目录。
package mcp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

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
	*http.Transport
	authHeader string
	authValue  string
}

// DiscoverTools 从已选后端端点读取工具名称。endpoint 来自权威 Backend，path 由用例按 MCP 路径契约校验。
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
	transport := &catalogTransport{Transport: &http.Transport{}, authHeader: authHeader, authValue: authValue}
	if tlsSettings != nil {
		target.Scheme = "https"
		transport.TLSClientConfig = &tls.Config{
			ServerName: tlsSettings.SNI,
			MinVersion: tls.VersionTLS12,
		}
	}

	defer transport.CloseIdleConnections()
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
		HTTPClient: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, &mcpsdk.ClientSessionOptions{ProtocolVersion: protocolVersion})
	if err != nil {
		return nil, wrapDiscoveryError(ctx, "connect to MCP server", err)
	}

	defer func() { _ = session.Close() }()

	if caps := session.InitializeResult().Capabilities; caps == nil || caps.Tools == nil {
		return nil, nil
	}

	return listToolNames(ctx, session)
}

// RoundTrip 限定管理端探测的出站操作，并限制 SDK 读取的响应体。
func (t *catalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	method := req.Header.Get("Mcp-Method")
	if req.Method != http.MethodPost || req.Header.Get("Mcp-Protocol-Version") != protocolVersion ||
		(method != "server/discover" && method != "tools/list") {
		return nil, errors.New("unsupported MCP catalog request")
	}

	if t.authHeader != "" {
		req = req.Clone(req.Context())
		req.Header.Set(t.authHeader, t.authValue)
	}

	response, err := t.Transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	response.Body = http.MaxBytesReader(nil, response.Body, maxResponseBytes)

	return response, nil
}

func listToolNames(ctx context.Context, session *mcpsdk.ClientSession) ([]string, error) {
	var params mcpsdk.ListToolsParams
	names := make(map[string]struct{})
	for range maxPages {
		page, err := session.ListTools(ctx, &params)
		if err != nil {
			return nil, wrapDiscoveryError(ctx, "read MCP tools", err)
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

func wrapDiscoveryError(ctx context.Context, stage string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", stage, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", stage, context.DeadlineExceeded)
	case ctx.Err() != nil:
		return fmt.Errorf("%s: %w", stage, ctx.Err())
	default:
		// SDK 的错误可能包含上游响应原文，只保留探测阶段用于排查。
		return errors.New(stage)
	}
}
