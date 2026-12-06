package envoy

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const aiIngressName = "ai/ingress"

type entryKey struct {
	routeName string
	hostName  string
}

// ingressTranslation 按公共 RDS 缓存 AI 入口合入结果；不保存尚未出现的公共 Host。
// source 与 entries 都是适配器拥有的只读消息，不引用调用方的领域配置。
type ingressTranslation struct {
	routes []*routev3.RouteConfiguration
	byName map[string]ingressRouteTranslation
}

type ingressRouteTranslation struct {
	source   *routev3.RouteConfiguration
	entries  map[string][]*routev3.Route
	resource *routev3.RouteConfiguration
}

// merge 只比较当前 RDS 的 Host 依赖，兄弟端口的入口变化不使本端口重新克隆。
func (t *ingressTranslation) merge(
	routes []*routev3.RouteConfiguration,
	entries map[entryKey][]*routev3.Route,
) ingressTranslation {
	next := ingressTranslation{byName: make(map[string]ingressRouteTranslation, len(routes))}
	for _, config := range routes {
		matched := make(map[string][]*routev3.Route)
		for _, host := range config.VirtualHosts {
			route, _, _ := strings.Cut(config.Name, "/https/")
			key := entryKey{routeName: route, hostName: host.Name}
			if len(entries[key]) != 0 {
				matched[host.Name] = entries[key]
			}
		}

		previous := t.byName[config.Name]
		if previous.source != config || !sameIngressEntries(previous.entries, matched) {
			previous = ingressRouteTranslation{source: config, entries: matched, resource: config}
			if len(matched) != 0 {
				previous.resource = mergeAIIngress(config, matched)
			}
		}

		next.byName[config.Name] = previous
		next.routes = append(next.routes, previous.resource)
	}

	return next
}

func newAIIngressCluster(socket string) (*clusterv3.Cluster, error) {
	cluster := &clusterv3.Cluster{
		Name:                 aiIngressName,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
		ConnectTimeout:       durationpb.New(5 * time.Second),
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: aiIngressName,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{LbEndpoints: []*endpointv3.LbEndpoint{{
				HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
					Address: &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: socket}}},
				}},
			}}}},
		},
	}
	if err := cluster.ValidateAll(); err != nil {
		return nil, fmt.Errorf("validate AI ingress cluster: %w", err)
	}

	return cluster, nil
}

// newAIIngressRoute 为模型或 MCP 生成转到 AI Proxy 的精确路径路由。
// 模型列表匹配 GET，模型创建匹配 POST。MCP 接管其余匹配方法，由 AI Proxy 返回非 POST 的 405。
func newAIIngressRoute(port int32, hostName, entryPath, protocol string, accessLogEnabled bool) *routev3.Route {
	match := &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Path{Path: entryPath}}
	name := aiIngressName + "/" + hostName + entryPath
	if protocol == "model" {
		method := http.MethodPost
		if entryPath == aidataplane.ModelListPath {
			method = http.MethodGet
			name = aiIngressName + "/model-list/" + hostName
		}

		match.Headers = []*routev3.HeaderMatcher{exactAIHeader(":method", method)}
	}

	route := &routev3.Route{
		Name:  name,
		Match: match,
		Action: &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: aiIngressName},
			Timeout:          durationpb.New(0),
		}},
		RequestHeadersToAdd: []*corev3.HeaderValueOption{
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.EntryProtocolHeader, Value: protocol},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.ListenerPortHeader, Value: strconv.Itoa(int(port))},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: aidataplane.HostNameHeader, Value: hostName},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
		},
		RequestHeadersToRemove: []string{aidataplane.TargetHeader},
	}

	// 只有生成公网请求 ID 的入口才为模型日志提供可信开始时间。
	if accessLogEnabled {
		route.RequestHeadersToAdd = append(route.RequestHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: accesslog.StartTimeHeader, Value: "%START_TIME%"},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	} else {
		route.RequestHeadersToRemove = append(route.RequestHeadersToRemove, accesslog.StartTimeHeader)
	}

	return route
}

// mergeAIIngress 按 Listener/Host 合入模型与 MCP 入口。AI 入口排在普通 HTTPRoute
// 之前，其他请求保持原匹配顺序；HTTP 与 AI 视图独立到达，尚未出现的公共 Host
// 不凭 AI 配置单独开放。不修改传入 proto，防止更新污染已发布的 Snapshot 或积累重复路由。
func mergeAIIngress(config *routev3.RouteConfiguration, entries map[string][]*routev3.Route) *routev3.RouteConfiguration {
	merged := proto.Clone(config).(*routev3.RouteConfiguration)
	scheme := "http"
	if strings.Contains(config.Name, "/https/") {
		scheme = "https"
	}

	for _, host := range merged.VirtualHosts {
		matched := entries[host.Name]
		if len(matched) == 0 {
			continue
		}

		routes := make([]*routev3.Route, 0, len(matched)+len(host.Routes))
		for _, route := range matched {
			if slices.ContainsFunc(route.RequestHeadersToAdd, func(option *corev3.HeaderValueOption) bool {
				header := option.GetHeader()

				return header.GetKey() == aidataplane.EntryProtocolHeader && header.GetValue() == "mcp"
			}) {
				route = proto.CloneOf(route)
				route.RequestHeadersToAdd = append(route.RequestHeadersToAdd, &corev3.HeaderValueOption{
					Header:       &corev3.HeaderValue{Key: aidataplane.EntrySchemeHeader, Value: scheme},
					AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
				})
			}

			routes = append(routes, route)
		}

		host.Routes = append(routes, host.Routes...)
	}

	return merged
}

func sameIngressEntries(a, b map[string][]*routev3.Route) bool {
	return maps.EqualFunc(a, b, func(a, b []*routev3.Route) bool {
		return slices.EqualFunc(a, b, func(a, b *routev3.Route) bool { return proto.Equal(a, b) })
	})
}
