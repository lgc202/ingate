package mcpproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const (
	maxToolsPages           = 10
	maxTargetTools          = 512
	maxExposedToolNameBytes = 128
	// 聚合目录需要读完每个目标的分页，给单个目标设置独立的总时限。
	targetCatalogTimeout = 10 * time.Second
)

type completeResult struct {
	ResultType string `json:"resultType"`
	mcpsdk.Cacheable
}

type discoverResult struct {
	completeResult
	SupportedVersions []string                         `json:"supportedVersions"`
	Capabilities      mcpsdk.ServerCapabilities        `json:"capabilities"`
	Meta              map[string]mcpsdk.Implementation `json:"_meta"`
}

type toolsResult struct {
	completeResult
	Tools []json.RawMessage `json:"tools"`
}

func (s *Service) handleMessage(
	ctx context.Context,
	params RequestParams,
	view aiconfig.MCPRouteView,
	message mcpprotocol.Message,
	route ResolvedRoute,
) (*http.Response, ResolvedRoute, error) {
	if len(message.ID) == 0 {
		return &http.Response{StatusCode: http.StatusAccepted, Body: http.NoBody}, route, nil
	}

	complete := completeResult{ResultType: "complete", Cacheable: mcpsdk.Cacheable{CacheScope: "private"}}
	var result any
	switch message.Method {
	case mcpprotocol.MethodDiscover:
		result = discoverResult{
			completeResult:    complete,
			SupportedVersions: []string{mcpprotocol.Version},
			Capabilities:      mcpsdk.ServerCapabilities{Tools: &mcpsdk.ToolCapabilities{}},
			Meta: map[string]mcpsdk.Implementation{
				mcpsdk.MetaKeyServerInfo: {Name: view.RouteName, Version: version.Get().String()},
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

		result = toolsResult{completeResult: complete, Tools: tools}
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

	body, err := message.RewriteToolCall(upstreamTool)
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
				attrs := []slog.Attr{
					slog.String("route", view.RouteName),
					slog.String("backend", target.NetworkBackendName),
					slog.String("tool_prefix", target.ToolPrefix),
				}
				s.logger.LogAttrs(ctx, slog.LevelWarn, "MCP target catalog request failed", append(attrs, catalogDiagnostics(ctx, err)...)...)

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

	conn, err := s.connectCatalog(ctx, target)
	if err != nil {
		return nil, err
	}

	defer func() {
		// The catalog transport is stateless and has no remote session to close.
		if err := conn.Close(); err != nil {
			attrs := []slog.Attr{slog.String("route", view.RouteName), slog.String("backend", target.NetworkBackendName)}
			s.logger.LogAttrs(ctx, slog.LevelWarn, "MCP catalog transport close failed", append(attrs, catalogDiagnostics(ctx, err)...)...)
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
			return nil, &catalogFailure{kind: "tool_limit"}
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

	return nil, &catalogFailure{kind: "page_limit"}
}

func (s *Service) exposeTool(
	ctx context.Context,
	view aiconfig.MCPRouteView,
	target aiconfig.MCPTarget,
	tool catalogTool,
	seen map[string]bool,
) (json.RawMessage, error) {
	name := tool.name
	if !aidataplane.ValidMCPToolName(name) {
		s.logger.WarnContext(ctx, "skipping MCP tool with an invalid name", "route", view.RouteName, "tool_prefix", target.ToolPrefix)

		return nil, nil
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

	return tool.encodeWithName(exposed)
}

// catalogDiagnostics 只提取已知安全字段，避免 SDK 错误文本回显上游载荷。
func catalogDiagnostics(ctx context.Context, err error) []slog.Attr {
	attrs := []slog.Attr{slog.String("failure_kind", catalogFailureKind(ctx, err))}
	if failure, ok := errors.AsType[*catalogFailure](err); ok {
		if failure.statusCode != 0 {
			attrs = append(attrs, slog.Int("status_code", failure.statusCode))
		}

		if failure.rpcCode != nil {
			attrs = append(attrs, slog.Int64("rpc_code", *failure.rpcCode))
		}

		if failure.cause != nil {
			err = failure.cause
		}
	}

	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		attrs = append(attrs, slog.String("error", catalogFailureKind(ctx, err)))
	case strings.Contains(err.Error(), ": failed to decode response:"), strings.Contains(err.Error(), ": failed to decode event:"):
		// SDK 展平错误，完整文本可能包含上游返回值。
		attrs = append(attrs, slog.String("error", "decode upstream JSON-RPC message"))
	default:
		if networkError, ok := errors.AsType[*net.OpError](err); ok {
			attrs = append(attrs, slog.String("network_error", networkError.Error()))
		} else if syntaxError, ok := errors.AsType[*json.SyntaxError](err); ok {
			attrs = append(attrs, slog.Int64("json_error_offset", syntaxError.Offset))
		} else if typeError, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			attrs = append(attrs, slog.Int64("json_error_offset", typeError.Offset), slog.String("json_expected_type", typeError.Type.String()))
		} else {
			attrs = append(attrs, slog.String("error_type", fmt.Sprintf("%T", err)))
		}
	}

	return attrs
}

func unknownToolError(id json.RawMessage) *mcpprotocol.Error {
	return &mcpprotocol.Error{Code: mcpprotocol.CodeInvalidParams, Message: "unknown MCP tool", ID: id}
}
