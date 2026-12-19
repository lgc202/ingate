package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	maxCatalogBytes         = 1 << 20
	maxToolsPages           = 10
	maxTargetTools          = 512
	maxExposedToolNameBytes = 128
	maxCatalogConcurrency   = 8
	// 聚合目录需要读完每个目标的分页，给单个目标设置独立的总时限。
	targetCatalogTimeout = 10 * time.Second
)

var mcpToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type catalogTransport struct {
	upstream http.RoundTripper
	target   snapshot.MCPTarget
}

type catalogPage struct {
	Tools      []catalogTool `json:"tools"`
	NextCursor string        `json:"nextCursor"`
}

type catalogTool struct {
	name   string
	fields map[string]json.RawMessage
}

// aggregateTools 并发拉取路由下所有可用后端的 tools/list，并按路由声明顺序合并结果。
// 单个后端失败只记告警跳过（部分降级）；若无可用后端返回 503，全部拉取失败返回 502。
func (p *Proxy) aggregateTools(ctx context.Context, route snapshot.MCPRoute) ([]json.RawMessage, error) {
	// 每个工作协程独占一个结果槽位，全部退出后按后端声明顺序合并。
	var group sync.WaitGroup
	sem := make(chan struct{}, min(max(len(route.Targets), 1), maxCatalogConcurrency))
	catalogs := make([][]json.RawMessage, len(route.Targets))
	attempts := 0
	for i, target := range route.Targets {
		if target.Unavailable {
			p.logger.WarnContext(ctx, "skipping unavailable MCP catalog target", "route", route.RouteName, "tool_prefix", target.ToolPrefix)

			continue
		}

		attempts++
		group.Go(func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			tools, err := p.listTargetTools(ctx, route, target)
			if err != nil {
				p.logger.WarnContext(ctx, "MCP target catalog request failed",
					"route", route.RouteName,
					"backend", target.NetworkBackendName,
					"tool_prefix", target.ToolPrefix,
					"err", err,
				)

				return
			}

			catalogs[i] = tools
		})
	}

	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if attempts == 0 {
		return nil, errUnavailable
	}

	var tools []json.RawMessage
	for _, catalog := range catalogs {
		if catalog == nil {
			continue
		}

		if tools == nil {
			tools = make([]json.RawMessage, 0, len(catalog))
		}

		tools = append(tools, catalog...)
	}

	if tools == nil {
		return nil, errForwardFailed
	}

	return tools, nil
}

// listTargetTools 通过 MCP Go SDK 无状态分页抓取单个后端的工具列表，
// 限制页数与工具总数，并过滤非法名、重名、超长名以及路由/调用方未授权的工具。
func (p *Proxy) listTargetTools(ctx context.Context, route snapshot.MCPRoute, target snapshot.MCPTarget) ([]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, targetCatalogTimeout)
	defer cancel()

	conn, err := p.connectCatalog(ctx, target)
	if err != nil {
		return nil, err
	}

	defer func() {
		// 目录连接是无状态的，没有需要关闭的远端会话。
		if err := conn.Close(); err != nil {
			p.logger.WarnContext(ctx, "MCP catalog transport close failed",
				"route", route.RouteName,
				"backend", target.NetworkBackendName,
				"err", err,
			)
		}
	}()

	result := make([]json.RawMessage, 0)
	seen := make(map[string]bool)
	var cursor string
	count := 0
	for page := 1; page <= maxToolsPages; page++ {
		tools, next, err := requestToolsPage(ctx, conn, page, cursor)
		if err != nil {
			return nil, err
		}

		count += len(tools)
		if count > maxTargetTools {
			return nil, errors.New("upstream catalog tool limit exceeded")
		}

		for _, tool := range tools {
			exposed, err := p.exposeTool(ctx, route, target, tool, seen)
			if err != nil {
				return nil, err
			}

			if exposed != nil {
				result = append(result, exposed)
			}
		}

		if next == "" {
			return result, nil
		}

		cursor = next
	}

	return nil, errors.New("upstream catalog page limit exceeded")
}

func (p *Proxy) connectCatalog(ctx context.Context, target snapshot.MCPTarget) (mcpsdk.Connection, error) {
	transport := &mcpsdk.StreamableClientTransport{
		Endpoint: "http://ingate-ai-egress" + target.BackendPath,
		HTTPClient: &http.Client{
			Transport:     catalogTransport{upstream: p.client.Transport, target: target},
			CheckRedirect: p.client.CheckRedirect,
		},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         maxCatalogBytes,
	}

	// 直接使用底层传输连接，不发送 initialize 请求。
	return transport.Connect(ctx)
}

func (p *Proxy) exposeTool(
	ctx context.Context,
	route snapshot.MCPRoute,
	target snapshot.MCPTarget,
	tool catalogTool,
	seen map[string]bool,
) (json.RawMessage, error) {
	name := tool.name
	if !mcpToolNamePattern.MatchString(name) {
		p.logger.WarnContext(ctx, "skipping MCP tool with an invalid name", "route", route.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
	}

	if !target.AllowsUpstreamTool(name) {
		return nil, nil
	}

	if seen[name] {
		p.logger.WarnContext(ctx, "skipping duplicate MCP tool", "route", route.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
	}

	seen[name] = true
	exposed := target.ToolPrefix + "__" + name
	if len(exposed) > maxExposedToolNameBytes {
		p.logger.WarnContext(ctx, "skipping MCP tool with an overlong exposed name", "route", route.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
	}

	if !route.AllowsConsumerTool(exposed) {
		return nil, nil
	}

	return tool.encodeWithName(exposed)
}

func (t catalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// 目录读取保持无状态：SSE 断流不能触发 SDK 恢复请求，也不能改用非 POST 路由。
	if request.Method != http.MethodPost {
		if request.Body != nil {
			_ = request.Body.Close()
		}

		return nil, fmt.Errorf("unexpected catalog HTTP method %q", request.Method)
	}

	request = request.Clone(request.Context())
	request.Header.Set(gateway.TargetHeader, t.target.TargetName)
	t.target.ApplyAuthentication(request.Header)
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Cache-Control", "no-store")

	response, err := t.upstream.RoundTrip(request)
	if err != nil {
		return nil, fmt.Errorf("upstream catalog request: %w", err)
	}

	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("upstream catalog HTTP status %d", response.StatusCode)
	}

	for _, encoding := range response.Header.Values("Content-Encoding") {
		if !strings.EqualFold(strings.TrimSpace(encoding), "identity") {
			_ = response.Body.Close()
			return nil, errors.New("unsupported upstream catalog content encoding")
		}
	}

	// 路由遵循无会话的 MCP 2026-07-28；移除遗留会话头，避免 SDK 清理时发送 DELETE。
	response.Header.Del("Mcp-Session-Id")
	response.Body = http.MaxBytesReader(nil, response.Body, maxCatalogBytes)

	return response, nil
}

func (t *catalogTool) UnmarshalJSON(raw []byte) error {
	if err := json.Unmarshal(raw, &t.fields); err != nil {
		// 非对象条目没有可暴露的工具名，由 exposeTool 统一跳过。
		return nil
	}

	_ = json.Unmarshal(t.fields["name"], &t.name)

	return nil
}

func (t catalogTool) encodeWithName(name string) (json.RawMessage, error) {
	encoded, _ := json.Marshal(name)
	t.fields["name"] = encoded

	return json.Marshal(t.fields)
}

func requestToolsPage(ctx context.Context, conn mcpsdk.Connection, page int, cursor string) ([]catalogTool, string, error) {
	// SDK 会把数字 ID 归一化为 int64；使用字符串 ID 避免非法小数或舍入后误判相等。
	id, _ := jsonrpc.MakeID(strconv.Itoa(page))
	params, err := json.Marshal(mcpsdk.ListToolsParams{
		Cursor: cursor,
		Meta: mcpsdk.Meta{
			mcpsdk.MetaKeyProtocolVersion:    Version,
			mcpsdk.MetaKeyClientCapabilities: struct{}{},
		},
	})
	if err != nil {
		return nil, "", err
	}

	// 收到一页结果后立即取消该次读取，即使上游在响应后仍保持 SSE 打开。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := conn.Write(ctx, &jsonrpc.Request{ID: id, Method: methodListTools, Params: params}); err != nil {
		return nil, "", err
	}

	for {
		message, err := conn.Read(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, "", err
			}

			// SDK 读取错误可能携带原始上游载荷，只返回固定摘要，不向上暴露正文。
			return nil, "", errors.New("read upstream catalog response")
		}

		switch message := message.(type) {
		case *jsonrpc.Request:
			if !message.IsCall() && message.Method != "" {
				continue
			}
		case *jsonrpc.Response:
			if message.ID != id {
				return nil, "", errors.New("upstream catalog response ID mismatch")
			}

			if message.Error != nil {
				if rpcErr, ok := errors.AsType[*jsonrpc.Error](message.Error); ok {
					return nil, "", fmt.Errorf("upstream catalog RPC error %d", rpcErr.Code)
				}

				return nil, "", errors.New("upstream catalog RPC error")
			}

			var decoded catalogPage
			if err := json.Unmarshal(message.Result, &decoded); err != nil {
				return nil, "", errors.New("invalid upstream catalog result")
			}

			return decoded.Tools, decoded.NextCursor, nil
		}

		return nil, "", errors.New("unexpected upstream catalog message")
	}
}
