package mcpproxy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const maxCatalogBytes = 1 << 20

type catalogTransport struct {
	upstream http.RoundTripper
	target   aiconfig.MCPTarget
}

type catalogPage struct {
	Tools      []catalogTool `json:"tools"`
	NextCursor string        `json:"nextCursor"`
}

type catalogTool struct {
	name   string
	fields map[string]json.RawMessage
}

type catalogFailure struct {
	kind       string
	statusCode int
	rpcCode    *int64
	cause      error
}

func (s *Service) connectCatalog(ctx context.Context, target aiconfig.MCPTarget) (mcpsdk.Connection, error) {
	transport := &mcpsdk.StreamableClientTransport{
		Endpoint: "http://ingate-ai-egress" + target.BackendPath,
		HTTPClient: &http.Client{
			Transport:     catalogTransport{upstream: s.client.Transport, target: target},
			CheckRedirect: s.client.CheckRedirect,
		},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         maxCatalogBytes,
	}

	// A direct transport connection sends no initialization request.
	return transport.Connect(ctx)
}

func requestToolsPage(ctx context.Context, conn mcpsdk.Connection, page int, cursor string) ([]catalogTool, string, error) {
	// The SDK normalizes numeric IDs to int64. A string prevents an invalid
	// fractional or rounded response ID from comparing equal to the request.
	id, _ := jsonrpc.MakeID(strconv.Itoa(page))
	params, err := json.Marshal(mcpsdk.ListToolsParams{
		Cursor: cursor,
		Meta: mcpsdk.Meta{
			mcpsdk.MetaKeyProtocolVersion:    mcpprotocol.Version,
			mcpsdk.MetaKeyClientCapabilities: struct{}{},
		},
	})
	if err != nil {
		return nil, "", err
	}

	// Cancel the POST's body read as soon as we have a page, even if the peer
	// leaves the SSE stream open after the response.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := conn.Write(ctx, &jsonrpc.Request{ID: id, Method: mcpprotocol.MethodListTools, Params: params}); err != nil {
		return nil, "", err
	}

	for {
		message, err := conn.Read(ctx)
		if err != nil {
			return nil, "", &catalogFailure{kind: "upstream_read", cause: err}
		}

		switch message := message.(type) {
		case *jsonrpc.Request:
			if !message.IsCall() && message.Method != "" {
				continue
			}
		case *jsonrpc.Response:
			if message.ID != id {
				return nil, "", &catalogFailure{kind: "response_id_mismatch"}
			}

			if message.Error != nil {
				failure := &catalogFailure{kind: "upstream_rpc_error"}
				if rpcError, ok := errors.AsType[*jsonrpc.Error](message.Error); ok {
					failure.rpcCode = &rpcError.Code
				}

				return nil, "", failure
			}

			return decodeToolsPage(message.Result)
		}

		return nil, "", &catalogFailure{kind: "unexpected_message"}
	}
}

func decodeToolsPage(raw json.RawMessage) ([]catalogTool, string, error) {
	var page catalogPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, "", &catalogFailure{kind: "invalid_result", cause: err}
	}

	return page.Tools, page.NextCursor, nil
}

func (t catalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// Catalog reads are stateless. In particular, a cut-off SSE stream must
	// not trigger an SDK resume request or use an Envoy route other than POST.
	if request.Method != http.MethodPost {
		if request.Body != nil {
			_ = request.Body.Close()
		}

		return nil, &catalogFailure{kind: "unexpected_method"}
	}

	request = request.Clone(request.Context())
	request.Header.Set(aidataplane.TargetHeader, t.target.TargetName)
	t.target.ApplyAuthentication(request.Header)
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Cache-Control", "no-store")

	response, err := t.upstream.RoundTrip(request)
	if err != nil {
		return nil, &catalogFailure{kind: "upstream_transport", cause: err}
	}

	if response.StatusCode != http.StatusOK {
		return nil, &catalogFailure{kind: "upstream_status", statusCode: response.StatusCode, cause: response.Body.Close()}
	}

	for _, encoding := range response.Header.Values("Content-Encoding") {
		if !strings.EqualFold(strings.TrimSpace(encoding), "identity") {
			return nil, &catalogFailure{kind: "upstream_encoding", cause: response.Body.Close()}
		}
	}

	// The routes use MCP 2026-07-28 without a session. Keep the SDK from
	// adopting a legacy session ID and sending a DELETE during cleanup.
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

func (e *catalogFailure) Error() string {
	return e.kind
}

func (e *catalogFailure) Unwrap() error {
	return e.cause
}

func catalogFailureKind(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	}

	if failure, ok := errors.AsType[*catalogFailure](err); ok {
		return failure.kind
	}

	return "catalog_request_failed"
}
