package envoy

import (
	"fmt"
	"net/http"
	"strconv"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	routerv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const (
	aiIngressName    = "ai/ingress"
	aiIngressCluster = "internal/ai-ingress"
	aiEgressName     = "ai/egress"
)

type ingressRoute struct {
	port      int32
	host      string
	path      string
	protocol  string
	scheme    string
	accessLog bool
}

// newAIIngressRoute 为模型或 MCP 生成转到 AI Proxy 的精确路径路由。
// 模型列表匹配 GET，模型创建匹配 POST；MCP 接管其余匹配方法，由 AI Proxy 返回非 POST 的 405。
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

func newAIEgressRoutes(entries []*routev3.Route) *routev3.RouteConfiguration {
	// 未知、缺失或已撤销目标明确拒绝，不回退到普通 HTTP 或其他 AI 后端。
	routes := append(entries, &routev3.Route{
		Name:   aiEgressName + "/unavailable",
		Match:  &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{Status: 503}},
	})

	return &routev3.RouteConfiguration{
		Name: aiEgressName,
		VirtualHosts: []*routev3.VirtualHost{{
			Name:    aiEgressName,
			Domains: []string{"*"},
			Routes:  routes,
		}},
	}
}

// newAIEgressRoute 按受信任目标 Header 和 POST 选择静态 Cluster，模型与 MCP 共用网络出口。
func newAIEgressRoute(target, cluster string) *routev3.Route {
	return &routev3.Route{
		Name: target,
		Match: &routev3.RouteMatch{
			PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"},
			Headers: []*routev3.HeaderMatcher{
				exactAIHeader(aidataplane.TargetHeader, target),
				exactAIHeader(":method", http.MethodPost),
			},
		},
		Action: &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier:     &routev3.RouteAction_Cluster{Cluster: cluster},
			HostRewriteSpecifier: &routev3.RouteAction_AutoHostRewrite{AutoHostRewrite: wrapperspb.Bool(true)},
			// 不让默认整体请求超时截断 SSE；运行时空闲/排空边界仍需组件验证。
			Timeout: durationpb.New(0),
		}},
		RequestHeadersToRemove: []string{aidataplane.TargetHeader},
	}
}

func newAIListener(socket string) (*listenerv3.Listener, error) {
	router, err := anypb.New(&routerv3.Router{})
	if err != nil {
		return nil, fmt.Errorf("marshal AI egress router: %w", err)
	}

	hcm, err := anypb.New(&hcmv3.HttpConnectionManager{
		StatPrefix: "ai_egress",
		RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{Rds: &hcmv3.Rds{
			ConfigSource:    adsConfigSource(),
			RouteConfigName: aiEgressName,
		}},
		HttpFilters: []*hcmv3.HttpFilter{{
			Name:       routerFilterName,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: router},
		}},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal AI egress connection manager: %w", err)
	}

	return &listenerv3.Listener{
		Name:    aiEgressName,
		Address: &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: socket, Mode: 0o660}}},
		FilterChains: []*listenerv3.FilterChain{{Filters: []*listenerv3.Filter{{
			Name:       hcmFilterName,
			ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: hcm},
		}}}},
	}, nil
}

func exactAIHeader(name, value string) *routev3.HeaderMatcher {
	return &routev3.HeaderMatcher{
		Name: name,
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{StringMatch: &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_Exact{Exact: value},
		}},
	}
}
