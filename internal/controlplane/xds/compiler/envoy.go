package compiler

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	mutationv3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	grpcaccesslogv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/grpc/v3"
	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ext_proc/v3"
	routerv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	wasmfilterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/wasm/v3"
	tlsinspectorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	earlymutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	wasmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/wasm/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	listenerAddress  = "0.0.0.0"
	hcmFilterName    = "envoy.filters.network.http_connection_manager"
	extProcFilter    = "envoy.filters.http.ext_proc"
	wasmFilterName   = "envoy.filters.http.wasm"
	routerFilterName = "envoy.filters.http.router"

	edgeSyncCluster  = "internal/edge-sync"
	edgeALSCluster   = "internal/edge-als"
	aiIngressCluster = "internal/ai-ingress"
	aiIngressName    = "ai/ingress"
	aiEgressName     = "ai/egress"
)

type wasmPluginConfig struct {
	WasmPath string `json:"wasmPath,omitempty"`
	RootID   string `json:"rootId,omitempty"`
}

func buildEnvoySnapshot(
	revision int64,
	portEntries map[int32][]*listenerEntry,
	usedUpstreams map[string]compiledUpstream,
	egressTargets map[string]string,
	tlsSecrets map[string]*tlsv3.Secret,
	opts Options,
) (*cachev3.Snapshot, error) {
	version := strconv.FormatInt(revision, 10)
	var listeners []cachetypes.Resource
	var routes []cachetypes.Resource
	var clusters []cachetypes.Resource
	var endpoints []cachetypes.Resource
	var secrets []cachetypes.Resource

	// 内部 UDS Cluster（edge-sync, edge-als, ai-ingress）。
	if opts.EdgeSyncSocket != "" {
		c, err := newGRPCSocketCluster(edgeSyncCluster, opts.EdgeSyncSocket, 2*time.Second)
		if err != nil {
			return nil, err
		}

		clusters = append(clusters, c)
	}

	if opts.EdgeALSSocket != "" {
		c, err := newGRPCSocketCluster(edgeALSCluster, opts.EdgeALSSocket, 2*time.Second)
		if err != nil {
			return nil, err
		}

		clusters = append(clusters, c)
	}

	if opts.AISocket != "" {
		c, err := newH2CSocketCluster(aiIngressCluster, opts.AISocket, 2*time.Second, defaultEgressMaxH2Streams)
		if err != nil {
			return nil, err
		}

		clusters = append(clusters, c)
	}

	// 业务与 AI/MCP 自包含上游 Cluster + EDS（1 资源 = 1 Cluster）。
	sortedClusters := make([]string, 0, len(usedUpstreams))
	for cName := range usedUpstreams {
		sortedClusters = append(sortedClusters, cName)
	}

	slices.Sort(sortedClusters)
	for _, cName := range sortedClusters {
		u := usedUpstreams[cName]
		c, cla, err := newUpstreamCluster(u, opts.SystemCABundle)
		if err != nil {
			return nil, err
		}

		clusters = append(clusters, c)
		if c.GetType() == clusterv3.Cluster_EDS && cla != nil {
			endpoints = append(endpoints, cla)
		}
	}

	// 公共端口 Listener + RDS。
	ports := make([]int32, 0, len(portEntries))
	for port := range portEntries {
		ports = append(ports, port)
	}

	slices.Sort(ports)
	for _, port := range ports {
		entries := portEntries[port]
		slices.SortFunc(entries, func(a, b *listenerEntry) int {
			return cmp.Compare(a.hostName, b.hostName)
		})

		l, rdsConfigs, err := buildPublicPortResources(port, entries, opts)
		if err != nil {
			return nil, err
		}

		listeners = append(listeners, l)
		for _, rc := range rdsConfigs {
			routes = append(routes, rc)
		}
	}

	// AI Egress Listener（仅当配置了 AIEgressSocket 时启用，且强制禁 Envoy ALS 防双计）。
	if opts.AIEgressSocket != "" {
		egressListener, err := newAIEgressListener(opts.AIEgressSocket, opts)
		if err != nil {
			return nil, err
		}

		listeners = append(listeners, egressListener)
		routes = append(routes, newAIEgressRouteConfig(egressTargets))
	}

	// 下游 TLS SDS Secret。
	secretNames := make([]string, 0, len(tlsSecrets))
	for name := range tlsSecrets {
		secretNames = append(secretNames, name)
	}

	slices.Sort(secretNames)
	for _, name := range secretNames {
		secrets = append(secrets, tlsSecrets[name])
	}

	snap, err := cachev3.NewSnapshot(version, map[resourcev3.Type][]cachetypes.Resource{
		resourcev3.ListenerType: listeners,
		resourcev3.RouteType:    routes,
		resourcev3.ClusterType:  clusters,
		resourcev3.EndpointType: endpoints,
		resourcev3.SecretType:   secrets,
	})
	if err != nil {
		return nil, fmt.Errorf("assemble Envoy snapshot: %w", err)
	}

	return snap, nil
}

func buildPublicPortResources(port int32, entries []*listenerEntry, opts Options) (*listenerv3.Listener, []*routev3.RouteConfiguration, error) {
	isHTTPS := len(entries) > 0 && entries[0].protocol == resource.ProtocolHTTPS
	if !isHTTPS {
		rc, err := buildRouteConfiguration(routeName(port), port, false, entries, opts)
		if err != nil {
			return nil, nil, err
		}

		filter, err := newPublicHTTPFilter(port, rc.Name, collectWasmPlugins(entries), opts)
		if err != nil {
			return nil, nil, err
		}

		listener := &listenerv3.Listener{
			Name:                          "listener/" + strconv.FormatInt(int64(port), 10),
			Address:                       socketAddress(listenerAddress, port),
			PerConnectionBufferLimitBytes: wrapperspb.UInt32(opts.PerConnBufferBytes),
			FilterChains:                  []*listenerv3.FilterChain{{Filters: []*listenerv3.Filter{filter}}},
		}

		return listener, []*routev3.RouteConfiguration{rc}, nil
	}

	inspector, err := anypb.New(&tlsinspectorv3.TlsInspector{})
	if err != nil {
		return nil, nil, fmt.Errorf("marshal TLS inspector: %w", err)
	}

	listener := &listenerv3.Listener{
		Name:                          "listener/" + strconv.FormatInt(int64(port), 10),
		Address:                       socketAddress(listenerAddress, port),
		PerConnectionBufferLimitBytes: wrapperspb.UInt32(opts.PerConnBufferBytes),
		ListenerFilters: []*listenerv3.ListenerFilter{{
			Name:       "envoy.filters.listener.tls_inspector",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: inspector},
		}},
	}

	var rdsConfigs []*routev3.RouteConfiguration
	for _, entry := range entries {
		rcSuffix := entry.hostname
		if rcSuffix == "" {
			rcSuffix = "default"
		}

		rcName := routeName(port) + "/https/" + rcSuffix
		rc, err := buildRouteConfiguration(rcName, port, true, []*listenerEntry{entry}, opts)
		if err != nil {
			return nil, nil, err
		}

		rdsConfigs = append(rdsConfigs, rc)

		socket, err := newDownstreamTLSSocket(entry.tlsSecret.Name)
		if err != nil {
			return nil, nil, err
		}

		filter, err := newPublicHTTPFilter(port, rcName, entry.wasmPlugins, opts)
		if err != nil {
			return nil, nil, err
		}

		match := &listenerv3.FilterChainMatch{
			TransportProtocol: "tls",
		}
		if entry.hostname != "" {
			match.ServerNames = []string{entry.hostname}
		}

		listener.FilterChains = append(listener.FilterChains, &listenerv3.FilterChain{
			FilterChainMatch: match,
			Filters:          []*listenerv3.Filter{filter},
			TransportSocket:  socket,
		})
	}

	return listener, rdsConfigs, nil
}

func buildRouteConfiguration(name string, port int32, secure bool, entries []*listenerEntry, opts Options) (*routev3.RouteConfiguration, error) {
	extProcDisabled, err := anypb.New(&extprocv3.ExtProcPerRoute{
		Override: &extprocv3.ExtProcPerRoute_Disabled{Disabled: true},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal ext_proc disabled per-route override: %w", err)
	}

	scheme := "http"
	if secure {
		scheme = "https"
	}

	rc := &routev3.RouteConfiguration{
		Name:                     name,
		IgnorePortInHostMatching: true,
	}

	for _, entry := range entries {
		domain := entry.hostname
		if domain == "" {
			domain = "*"
		}

		vh := &routev3.VirtualHost{
			Name:    entry.hostName,
			Domains: []string{domain},
		}

		// AI 与 MCP 精确路由优先于普通 HTTP 路由，直接转到 ai.sock，并绕过 HTTP ext_proc。
		if entry.hasModel && opts.AISocket != "" {
			for _, path := range []string{
				gateway.ModelChatCompletionsPath,
				gateway.ModelResponsesPath,
				gateway.ModelMessagesPath,
				gateway.ModelListPath,
			} {
				r := newAIIngressRoute(port, entry.hostName, path, "model", scheme, opts.EdgeALSSocket != "" && path != gateway.ModelListPath)
				if opts.EdgeSyncSocket != "" {
					r.TypedPerFilterConfig = map[string]*anypb.Any{extProcFilter: extProcDisabled}
				}

				vh.Routes = append(vh.Routes, r)
			}
		}

		if opts.AISocket != "" {
			sortedMCPPaths := slices.Clone(entry.mcpPaths)
			slices.Sort(sortedMCPPaths)
			for _, path := range sortedMCPPaths {
				r := newAIIngressRoute(port, entry.hostName, path, "mcp", scheme, opts.EdgeALSSocket != "")
				if opts.EdgeSyncSocket != "" {
					r.TypedPerFilterConfig = map[string]*anypb.Any{extProcFilter: extProcDisabled}
				}

				vh.Routes = append(vh.Routes, r)
			}
		}

		// 普通 HTTP 路由按 Exact > 最长 Prefix 排序，支持多目标加权分流，并通过 GrpcInitialMetadata 传递可信路由身份给 ext_proc。
		httpRoutes := slices.Clone(entry.httpRoute)
		slices.SortStableFunc(httpRoutes, compareHTTPRoutes)
		for _, hr := range httpRoutes {
			match, err := newHTTPRouteMatch(hr.pathType, hr.path)
			if err != nil {
				return nil, fmt.Errorf("route %q: %w", hr.name, err)
			}

			r := &routev3.Route{
				Name:  hr.name,
				Match: match,
			}
			switch len(hr.targets) {
			case 0:
				r.Action = &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{Status: http.StatusInternalServerError}}
			case 1:
				r.Action = &routev3.Route_Route{Route: &routev3.RouteAction{
					ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: hr.targets[0].clusterName},
				}}
			default:
				weighted := make([]*routev3.WeightedCluster_ClusterWeight, len(hr.targets))
				for i, t := range hr.targets {
					weighted[i] = &routev3.WeightedCluster_ClusterWeight{
						Name:   t.clusterName,
						Weight: wrapperspb.UInt32(max(t.weight, 1)),
					}
				}

				r.Action = &routev3.Route_Route{Route: &routev3.RouteAction{
					ClusterSpecifier: &routev3.RouteAction_WeightedClusters{
						WeightedClusters: &routev3.WeightedCluster{Clusters: weighted},
					},
				}}
			}

			if opts.EdgeSyncSocket != "" {
				if !hr.requireEdge {
					r.TypedPerFilterConfig = map[string]*anypb.Any{extProcFilter: extProcDisabled}
				} else {
					extProcOverride, err := anypb.New(&extprocv3.ExtProcPerRoute{
						Override: &extprocv3.ExtProcPerRoute_Overrides{
							Overrides: &extprocv3.ExtProcOverrides{
								GrpcInitialMetadata: []*corev3.HeaderValue{
									{Key: gateway.ExtProcMetaNamespace, Value: hr.routeNamespace},
									{Key: gateway.ExtProcMetaRouteName, Value: hr.routeName},
								},
							},
						},
					})
					if err != nil {
						return nil, fmt.Errorf("marshal ext_proc route metadata for %q: %w", hr.name, err)
					}

					r.TypedPerFilterConfig = map[string]*anypb.Any{extProcFilter: extProcOverride}
				}
			}

			vh.Routes = append(vh.Routes, r)
		}

		rc.VirtualHosts = append(rc.VirtualHosts, vh)
	}

	if secure && len(entries) > 0 && entries[0].hostname != "" {
		rc.VirtualHosts = append(rc.VirtualHosts, misdirectedHost())
	}

	return rc, nil
}

func newPublicHTTPFilter(port int32, routeConfigName string, wasmPlugins []resource.PluginBinding, opts Options) (*listenerv3.Filter, error) {
	routerConfig, err := anypb.New(&routerv3.Router{})
	if err != nil {
		return nil, fmt.Errorf("marshal router filter: %w", err)
	}

	var filters []*hcmv3.HttpFilter
	if opts.EdgeSyncSocket != "" {
		extProcCfg, err := anypb.New(&extprocv3.ExternalProcessor{
			GrpcService: &corev3.GrpcService{
				TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
					EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{ClusterName: edgeSyncCluster},
				},
			},
			FailureModeAllow: true,
			MessageTimeout:   durationpb.New(defaultExtProcMessageTimout),
			ProcessingMode: &extprocv3.ProcessingMode{
				RequestHeaderMode:   extprocv3.ProcessingMode_SEND,
				ResponseHeaderMode:  extprocv3.ProcessingMode_SKIP,
				RequestBodyMode:     extprocv3.ProcessingMode_NONE,
				ResponseBodyMode:    extprocv3.ProcessingMode_NONE,
				RequestTrailerMode:  extprocv3.ProcessingMode_SKIP,
				ResponseTrailerMode: extprocv3.ProcessingMode_SKIP,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("marshal ext_proc filter: %w", err)
		}

		filters = append(filters, &hcmv3.HttpFilter{
			Name:       extProcFilter,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: extProcCfg},
		})
	}

	for _, wp := range wasmPlugins {
		wf, err := buildWasmHTTPFilter(wp)
		if err != nil {
			return nil, err
		}

		filters = append(filters, wf)
	}

	filters = append(filters, &hcmv3.HttpFilter{
		Name:       routerFilterName,
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: routerConfig},
	})

	hcm := &hcmv3.HttpConnectionManager{
		StatPrefix:        "listener_" + strconv.FormatInt(int64(port), 10),
		StreamIdleTimeout: durationpb.New(opts.StreamIdleTimeout),
		RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{Rds: &hcmv3.Rds{
			ConfigSource:    adsConfigSource(),
			RouteConfigName: routeConfigName,
		}},
		HttpFilters: filters,
	}

	// 入口始终剥离客户端伪造的内部身份/元数据头，避免 ext_proc 或上游信任客户端伪造头。
	if err := configureEarlyHeaderSanitizer(hcm); err != nil {
		return nil, err
	}

	if opts.EdgeALSSocket != "" {
		if err := configureAccessLog(hcm); err != nil {
			return nil, err
		}
	}

	hcmConfig, err := anypb.New(hcm)
	if err != nil {
		return nil, fmt.Errorf("marshal HTTP connection manager: %w", err)
	}

	return &listenerv3.Filter{
		Name:       hcmFilterName,
		ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: hcmConfig},
	}, nil
}

func configureEarlyHeaderSanitizer(hcm *hcmv3.HttpConnectionManager) error {
	mutation, err := anypb.New(&earlymutationv3.HeaderMutation{Mutations: []*mutationv3.HeaderMutation{
		{Action: &mutationv3.HeaderMutation_Remove{Remove: "x-request-id"}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.ConsumerHeader}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.ConsumerUIDHeader}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.PrincipalHeader}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.SessionDegradedHeader}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.ExtProcMetaNamespace}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: gateway.ExtProcMetaRouteName}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: "x-ingate-namespace"}},
		{Action: &mutationv3.HeaderMutation_Remove{Remove: "x-ingate-route"}},
	}})
	if err != nil {
		return fmt.Errorf("marshal early header mutation: %w", err)
	}

	hcm.EarlyHeaderMutationExtensions = []*corev3.TypedExtensionConfig{{
		Name:        "envoy.http.early_header_mutation.header_mutation",
		TypedConfig: mutation,
	}}
	hcm.GenerateRequestId = wrapperspb.Bool(true)
	hcm.AlwaysSetRequestIdInResponse = true

	return nil
}

func configureAccessLog(hcm *hcmv3.HttpConnectionManager) error {
	config, err := anypb.New(&grpcaccesslogv3.HttpGrpcAccessLogConfig{
		CommonConfig: &grpcaccesslogv3.CommonGrpcAccessLogConfig{
			LogName: accesslog.PublicLogName,
			GrpcService: &corev3.GrpcService{
				TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
					EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{ClusterName: edgeALSCluster},
				},
			},
			TransportApiVersion: corev3.ApiVersion_V3,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal Envoy access log: %w", err)
	}

	hcm.AccessLog = []*accesslogv3.AccessLog{{
		Name:       "envoy.access_loggers.http_grpc",
		ConfigType: &accesslogv3.AccessLog_TypedConfig{TypedConfig: config},
	}}

	return nil
}

func newAIIngressRoute(port int32, hostName, path, protocol, scheme string, withAccessLog bool) *routev3.Route {
	match := &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Path{Path: path}}
	name := aiIngressName + "/" + hostName + path
	if protocol == "model" {
		method := http.MethodPost
		if path == gateway.ModelListPath {
			method = http.MethodGet
			name = aiIngressName + "/model-list/" + hostName
		}

		match.Headers = []*routev3.HeaderMatcher{exactHeader(":method", method)}
	}

	r := &routev3.Route{
		Name:  name,
		Match: match,
		Action: &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: aiIngressCluster},
			Timeout:          durationpb.New(0),
		}},
		RequestHeadersToAdd: []*corev3.HeaderValueOption{
			{
				Header:       &corev3.HeaderValue{Key: gateway.EntryProtocolHeader, Value: protocol},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: gateway.ListenerPortHeader, Value: strconv.Itoa(int(port))},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
			{
				Header:       &corev3.HeaderValue{Key: gateway.HostNameHeader, Value: hostName},
				AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
			},
		},
		RequestHeadersToRemove: []string{gateway.TargetHeader},
	}

	if withAccessLog {
		r.RequestHeadersToAdd = append(r.RequestHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: accesslog.StartTimeHeader, Value: "%START_TIME%"},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	} else {
		r.RequestHeadersToRemove = append(r.RequestHeadersToRemove, accesslog.StartTimeHeader)
	}

	if protocol == "mcp" {
		r.RequestHeadersToAdd = append(r.RequestHeadersToAdd, &corev3.HeaderValueOption{
			Header:       &corev3.HeaderValue{Key: gateway.EntrySchemeHeader, Value: scheme},
			AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
		})
	}

	return r
}

// newAIEgressListener 创建 AI 统一出口 UDS Listener。
// 明确不挂载 Envoy ALS（避免与公网入口 ALS 双计），并配置 H2C 与流控上限。
func newAIEgressListener(socket string, opts Options) (*listenerv3.Listener, error) {
	router, err := anypb.New(&routerv3.Router{})
	if err != nil {
		return nil, fmt.Errorf("marshal AI egress router: %w", err)
	}

	hcm, err := anypb.New(&hcmv3.HttpConnectionManager{
		StatPrefix:        "ai_egress",
		CodecType:         hcmv3.HttpConnectionManager_AUTO,
		StreamIdleTimeout: durationpb.New(opts.StreamIdleTimeout),
		Http2ProtocolOptions: &corev3.Http2ProtocolOptions{
			MaxConcurrentStreams: wrapperspb.UInt32(defaultEgressMaxH2Streams),
		},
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
		Name:                          aiEgressName,
		Address:                       &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: socket, Mode: 0o660}}},
		PerConnectionBufferLimitBytes: wrapperspb.UInt32(opts.PerConnBufferBytes),
		FilterChains: []*listenerv3.FilterChain{{Filters: []*listenerv3.Filter{{
			Name:       hcmFilterName,
			ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: hcm},
		}}}},
	}, nil
}

func newAIEgressRouteConfig(targets map[string]string) *routev3.RouteConfiguration {
	targetNames := make([]string, 0, len(targets))
	for target := range targets {
		targetNames = append(targetNames, target)
	}

	slices.Sort(targetNames)

	routes := make([]*routev3.Route, 0, len(targetNames)+1)
	for _, target := range targetNames {
		routes = append(routes, &routev3.Route{
			Name: target,
			Match: &routev3.RouteMatch{
				PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"},
				Headers: []*routev3.HeaderMatcher{
					exactHeader(gateway.TargetHeader, target),
					exactHeader(":method", http.MethodPost),
				},
			},
			Action: &routev3.Route_Route{Route: &routev3.RouteAction{
				ClusterSpecifier:     &routev3.RouteAction_Cluster{Cluster: targets[target]},
				HostRewriteSpecifier: &routev3.RouteAction_AutoHostRewrite{AutoHostRewrite: wrapperspb.Bool(true)},
				Timeout:              durationpb.New(0),
			}},
			RequestHeadersToRemove: []string{gateway.TargetHeader},
		})
	}

	routes = append(routes, &routev3.Route{
		Name:   aiEgressName + "/unavailable",
		Match:  &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{Status: http.StatusServiceUnavailable}},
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

func appendWasmPluginUnique(dst []resource.PluginBinding, plugin resource.PluginBinding) []resource.PluginBinding {
	for _, existing := range dst {
		if existing.Name == plugin.Name {
			return dst
		}
	}

	return append(dst, plugin)
}

func collectWasmPlugins(entries []*listenerEntry) []resource.PluginBinding {
	var out []resource.PluginBinding
	for _, entry := range entries {
		for _, p := range entry.wasmPlugins {
			out = appendWasmPluginUnique(out, p)
		}
	}

	return out
}

func hostHasAccountRule(hostname string, accountHosts map[string]struct{}) bool {
	if len(accountHosts) == 0 {
		return false
	}

	if _, ok := accountHosts["*"]; ok {
		return true
	}

	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "" {
		// 未限定 Hostname 的监听可能承载任意域名，存在启用账号规则时必须经过 ext_proc。
		return true
	}

	_, ok := accountHosts[h]

	return ok
}

func buildWasmHTTPFilter(binding resource.PluginBinding) (*hcmv3.HttpFilter, error) {
	var parsed wasmPluginConfig
	if len(binding.Config) > 0 {
		_ = json.Unmarshal(binding.Config, &parsed)
	}

	wasmPath := parsed.WasmPath
	if wasmPath == "" {
		wasmPath = "/etc/ingate/wasm/" + binding.Name + ".wasm"
	}

	rootID := parsed.RootID
	if rootID == "" {
		rootID = binding.Name
	}

	var pluginCfg *anypb.Any
	if len(binding.Config) > 0 {
		var err error
		pluginCfg, err = anypb.New(wrapperspb.String(string(binding.Config)))
		if err != nil {
			return nil, fmt.Errorf("marshal wasm plugin %q config: %w", binding.Name, err)
		}
	}

	typedCfg, err := anypb.New(&wasmfilterv3.Wasm{
		Config: &wasmv3.PluginConfig{
			Name:          binding.Name,
			RootId:        rootID,
			FailurePolicy: wasmv3.FailurePolicy_FAIL_OPEN,
			Configuration: pluginCfg,
			Vm: &wasmv3.PluginConfig_VmConfig{
				VmConfig: &wasmv3.VmConfig{
					Runtime: "envoy.wasm.runtime.v8",
					Code: &corev3.AsyncDataSource{
						Specifier: &corev3.AsyncDataSource_Local{
							Local: &corev3.DataSource{
								Specifier: &corev3.DataSource_Filename{Filename: wasmPath},
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal wasm filter %q: %w", binding.Name, err)
	}

	return &hcmv3.HttpFilter{
		Name:       wasmFilterName + "." + binding.Name,
		ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: typedCfg},
	}, nil
}
