package mcpproxy

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
)

func TestListTargetToolsBoundsAndFiltersCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, tools, next string
		wantTools, calls  int
		wantErr           bool
	}{
		{name: "duplicates and overlong names", tools: `{"name":"search"},{"name":"search"},{"name":"` + strings.Repeat("a", maxExposedToolNameBytes) + `"}`, wantTools: 1, calls: 1},
		{name: "maximum tools", tools: strings.Repeat(`{"name":"search"},`, maxTargetTools-1) + `{"name":"search"}`, wantTools: 1, calls: 1},
		{name: "too many upstream tools", tools: strings.Repeat(`{"name":"search"},`, maxTargetTools) + `{"name":"search"}`, calls: 1, wantErr: true},
		{name: "endless upstream pagination", next: "continue", calls: maxToolsPages, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"tools":[%s],"nextCursor":%q}}`, strconv.Itoa(calls), tc.tools, tc.next)

				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			service := New(nil, client, slog.New(slog.DiscardHandler))
			target := aiconfig.MCPTarget{ToolPrefix: "tools", BackendPath: "/stream", TargetName: "target"}

			tools, err := service.listTargetTools(t.Context(), aiconfig.MCPRouteView{RouteName: "team-a/route"}, target)

			if len(tools) != tc.wantTools || calls != tc.calls || (err != nil) != tc.wantErr {
				t.Errorf("listTargetTools() tools/calls/error = %d/%d/%v, want %d/%d/error=%t", len(tools), calls, err, tc.wantTools, tc.calls, tc.wantErr)
			}
		})
	}
}
