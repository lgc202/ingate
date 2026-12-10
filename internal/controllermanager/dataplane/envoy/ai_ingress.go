package envoy

import (
	"net/http"
	"strconv"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const aiIngressName = "ai/ingress"

const aiIngressCluster = "internal/ai-ingress"

type ingressRoute struct {
	port      int32
	host      string
	path      string
	protocol  string
	scheme    string
	accessLog bool
}

// newAIIngressRoute 为模型或 MCP 生成转到 AI Proxy 的精确路径路由。
// 模型列表匹配 GET，模型创建匹配 POST。MCP 接管其余匹配方法，由 AI Proxy 返回非 POST 的 405。
func newAIIngressRoute(entry ingressRoute) *routev3.Route {
	match := &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Path{Path: entry.path}}
	name := aiIngressName + "/" + entry.host + entry.path
	if entry.protocol == "model" {
		method := http.MethodPost
		if entry.path == aidataplane.ModelListPath {
			method = http.MethodGet
			name = aiIngressName + "/model-list/" + entry.host
		}

		match.Headers = []*routev3.HeaderMatcher{exactAIHeader(":method", method)}
	}

	route := &routev3.Route{
		Name:  name,
		Match: match,
		Action: &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: aiIngressCluster},
			Timeout:          durationpb.New(0),
		}},
		RequestHeadersToAdd: []*corev3.HeaderValueOption{
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.EntryProtocolHeader, Value: entry.protocol},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.ListenerPortHeader, Value: strconv.Itoa(int(entry.port))},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.HostNameHeader, Value: entry.host},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
		},
		RequestHeadersToRemove: []string{aidataplane.TargetHeader},
	}

	// 只有生成公网请求 ID 的入口才为模型日志提供可信开始时间。
	if entry.accessLog {
		route.RequestHeadersToAdd = append(route.RequestHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: accesslog.StartTimeHeader, Value: "%START_TIME%"},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	} else {
		route.RequestHeadersToRemove = append(route.RequestHeadersToRemove, accesslog.StartTimeHeader)
	}

	if entry.protocol == "mcp" {
		route.RequestHeadersToAdd = append(route.RequestHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: aidataplane.EntrySchemeHeader, Value: entry.scheme},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	}

	return route
}
