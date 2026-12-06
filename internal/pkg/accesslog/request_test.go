package accesslog

import "testing"

func TestRouteNamespaceDistinguishesHTTPAndAIIngress(t *testing.T) {
	for _, tt := range []struct {
		route string
		want  string
	}{
		{route: "ai/ingress/rule/0/match/0", want: "ai"},
		{route: "ai/ingress/gateway/team-a/public/listener/api/v1/responses", want: "team-a"},
		{route: "ai/ingress/model-list/gateway/team-b/public/listener/api", want: "team-b"},
		{route: ""},
	} {
		if got := RouteNamespace(tt.route); got != tt.want {
			t.Errorf("RouteNamespace(%q) = %q, want %q", tt.route, got, tt.want)
		}
	}
}
