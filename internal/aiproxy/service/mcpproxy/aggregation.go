package mcpproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const (
	maxToolsPages           = 10
	maxTargetTools          = 512
	maxExposedToolNameBytes = 128
	// 聚合目录需要读完每个目标的分页，给单个目标设置独立的总时限。
	targetCatalogTimeout = 10 * time.Second
)

func (s *Service) handleMessage(
	ctx context.Context,
	params RequestParams,
	view aiconfig.MCPRouteView,
	message mcpprotocol.Message,
	route ResolvedRoute,
) (*http.Response, ResolvedRoute, error) {
	if len(message.ID) == 0 {
		return nil, route, &mcpprotocol.Error{
			Code: mcpprotocol.CodeMethodNotFound, Message: "method not supported on MCP route",
		}
	}

	var result any
	switch message.Method {
	case mcpprotocol.MethodDiscover:
		result = map[string]any{
			"resultType":        "complete",
			"supportedVersions": []string{mcpprotocol.Version},
			"capabilities":      map[string]any{"tools": struct{}{}},
			"cacheScope":        "private",
			"ttlMs":             0,
			"_meta": map[string]any{
				"io.modelcontextprotocol/serverInfo": map[string]string{
					"name":    view.RouteName,
					"version": version.Get().String(),
				},
			},
		}
	case "ping":
		result = struct{}{}
	case mcpprotocol.MethodListTools:
		if message.HasCursor {
			return nil, route, &mcpprotocol.Error{
				Code: mcpprotocol.CodeInvalidParams, Message: "cursor is not supported on MCP route", ID: message.ID,
			}
		}

		tools, err := s.aggregateTools(ctx, view)
		if err != nil {
			return nil, route, err
		}

		result = map[string]any{
			"resultType": "complete",
			"cacheScope": "private",
			"ttlMs":      0,
			"tools":      tools,
		}
	case mcpprotocol.MethodCallTool:
		return s.callTool(ctx, params, view, message, route)
	default:
		return nil, route, &mcpprotocol.Error{
			Code: mcpprotocol.CodeMethodNotFound, Message: "method not supported on MCP route", ID: message.ID,
		}
	}

	response, err := mcpprotocol.NewJSONRPCResultResponse(message.ID, result)
	if err != nil {
		return nil, route, fmt.Errorf("%w: %w", ErrForwardFailed, err)
	}

	return response, route, nil
}

func (s *Service) callTool(
	ctx context.Context,
	params RequestParams,
	view aiconfig.MCPRouteView,
	message mcpprotocol.Message,
	route ResolvedRoute,
) (*http.Response, ResolvedRoute, error) {
	if !view.AllowsConsumerTool(message.Name) {
		return nil, route, ErrForbidden
	}

	prefix, upstreamTool, ok := strings.Cut(message.Name, "__")
	if !ok || upstreamTool == "" || len(message.Name) > maxExposedToolNameBytes {
		return nil, route, unknownToolError(message.ID)
	}

	target, ok := view.TargetForPrefix(prefix)
	if !ok || !target.AllowsUpstreamTool(upstreamTool) {
		return nil, route, unknownToolError(message.ID)
	}

	route.BackendName = target.NetworkBackendName
	if target.Unavailable {
		return nil, route, ErrUnavailable
	}

	body, err := mcpprotocol.RewriteToolCallRequest(params.Body, upstreamTool)
	if err != nil {
		return nil, route, fmt.Errorf("%w: %w", ErrForwardFailed, err)
	}

	params.Body = body
	request, err := newMCPRequest(ctx, params, target)
	if err != nil {
		return nil, route, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	request.Header.Set("Mcp-Name", mcpprotocol.EncodeNameHeader(upstreamTool))
	request.Header.Set("Mcp-Method", mcpprotocol.MethodCallTool)
	request.Header.Set("MCP-Protocol-Version", mcpprotocol.Version)
	request.Header.Del("Mcp-Session-Id")
	request.Header.Del("Last-Event-ID")
	response, err := s.forwardRequest(request)
	if err != nil {
		return nil, route, err
	}

	if response.StatusCode >= http.StatusInternalServerError {
		// 出口返回 5xx 时，仅拒绝本次命中的目标，不更改路由视图。
		return nil, route, errors.Join(ErrUnavailable, response.Body.Close())
	}

	return response, route, nil
}

func (s *Service) aggregateTools(ctx context.Context, view aiconfig.MCPRouteView) ([]json.RawMessage, error) {
	// 每个工作协程独占一个结果槽位，全部退出后按后端声明顺序合并。
	var group sync.WaitGroup
	catalogs := make([][]json.RawMessage, len(view.Targets))
	attempts := 0
	for i, target := range view.Targets {
		if target.Unavailable {
			s.logger.WarnContext(ctx, "skipping unavailable MCP catalog target", "route", view.RouteName, "tool_prefix", target.ToolPrefix)

			continue
		}

		attempts++
		group.Go(func() {
			tools, err := s.listTargetTools(ctx, view, target)
			if err != nil {
				// 上游响应和错误原因可能包含上游回显的凭据。
				s.logger.WarnContext(ctx, "MCP target catalog request failed",
					"route", view.RouteName, "backend", target.NetworkBackendName, "tool_prefix", target.ToolPrefix)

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
		return nil, ErrUnavailable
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
		return nil, ErrForwardFailed
	}

	return tools, nil
}

func (s *Service) listTargetTools(ctx context.Context, view aiconfig.MCPRouteView, target aiconfig.MCPTarget) ([]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, targetCatalogTimeout)
	defer cancel()

	result := make([]json.RawMessage, 0)
	seen := make(map[string]bool)
	var cursor string
	count := 0
	for page := 1; page <= maxToolsPages; page++ {
		tools, next, err := s.requestToolsPage(ctx, target, page, cursor)
		if err != nil {
			return nil, err
		}

		count += len(tools)
		if count > maxTargetTools {
			return nil, errors.New("MCP target catalog exceeds tool limit")
		}

		for _, tool := range tools {
			exposed, err := s.exposeTool(ctx, view, target, tool, seen)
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

	return nil, errors.New("MCP target catalog exceeds page limit")
}

func (s *Service) exposeTool(
	ctx context.Context,
	view aiconfig.MCPRouteView,
	target aiconfig.MCPTarget,
	tool json.RawMessage,
	seen map[string]bool,
) (json.RawMessage, error) {
	name, err := mcpprotocol.ToolName(tool)
	if err != nil {
		return nil, err
	}

	if !target.AllowsUpstreamTool(name) {
		return nil, nil
	}

	if seen[name] {
		s.logger.WarnContext(ctx, "skipping duplicate MCP tool", "route", view.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
	}

	seen[name] = true
	exposed := target.ToolPrefix + "__" + name
	if len(exposed) > maxExposedToolNameBytes {
		s.logger.WarnContext(ctx, "skipping MCP tool with an overlong exposed name", "route", view.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
	}

	if !view.AllowsConsumerTool(exposed) {
		return nil, nil
	}

	return mcpprotocol.RewriteToolName(tool, exposed)
}

func (s *Service) requestToolsPage(
	ctx context.Context,
	target aiconfig.MCPTarget,
	page int,
	cursor string,
) ([]json.RawMessage, string, error) {
	params := map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    mcpprotocol.Version,
		"io.modelcontextprotocol/clientCapabilities": struct{}{},
	}}
	if cursor != "" {
		params["cursor"] = cursor
	}

	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": page, "method": mcpprotocol.MethodListTools, "params": params})
	if err != nil {
		return nil, "", err
	}

	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json, text/event-stream")
	headers.Set("Accept-Encoding", "identity")
	headers.Set("Cache-Control", "no-store")
	headers.Set("Mcp-Method", mcpprotocol.MethodListTools)
	headers.Set("MCP-Protocol-Version", mcpprotocol.Version)
	request, err := newMCPRequest(ctx, RequestParams{Method: http.MethodPost, Header: headers, Body: body}, target)
	if err != nil {
		return nil, "", err
	}

	response, err := s.forwardRequest(request)
	if err != nil {
		return nil, "", err
	}

	tools, next, err := mcpprotocol.ExtractToolsPage(response)
	if err := errors.Join(err, response.Body.Close()); err != nil {
		return nil, "", err
	}

	return tools, next, nil
}

func unknownToolError(id json.RawMessage) *mcpprotocol.Error {
	return &mcpprotocol.Error{Code: mcpprotocol.CodeInvalidParams, Message: "unknown MCP tool", ID: id}
}
