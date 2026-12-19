// Package compiler 实现控制面无副作用快照编译器，将 resource.Snapshot 编译为
// Envoy Delta ADS 快照以及物理分离的 AI/Edge 数据面资源集合。
package compiler

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

const (
	defaultSystemCABundle       = "/etc/ssl/certs/ca-certificates.crt"
	defaultStreamIdleTimeout    = 90 * time.Second
	defaultPerConnBufferBytes   = 64 * 1024
	defaultEgressMaxH2Streams   = 100
	defaultExtProcMessageTimout = 200 * time.Millisecond
)

// ResourceState 表示控制面或数据面对单个资源的最新观测状态。
type ResourceState string

const (
	ResourceStateActive   ResourceState = "active"
	ResourceStateDegraded ResourceState = "degraded"
	ResourceStateInvalid  ResourceState = "invalid"
	ResourceStatePending  ResourceState = "pending"
)

// ObservedStatus 保存单条资源的观测状态载荷（以 JSON 旁路持久化至 opsstore）。
type ObservedStatus struct {
	State           ResourceState `json:"state"`
	ObservedVersion int64         `json:"observedVersion"`
	Reason          string        `json:"reason,omitempty"`
	Message         string        `json:"message,omitempty"`
	UpdatedAt       time.Time     `json:"updatedAt,omitempty"`
}

// ResourceStatus 描述单条资源在一次编译后的定位标识与收敛状态。
type ResourceStatus struct {
	Cluster      string
	ResourceKind resource.Kind
	Namespace    string
	Name         string
	Status       ObservedStatus
}

// CompileReport 返回一次快照发布生成的版本与资源状态明细。
type CompileReport struct {
	Revision         int64
	ResourceStatuses []ResourceStatus
}

// Options 配置数据面本机 UDS 路径、系统 CA 与流控参数。
type Options struct {
	EdgeSyncSocket     string
	EdgeALSSocket      string
	AISocket           string
	AIEgressSocket     string
	SystemCABundle     string
	StreamIdleTimeout  time.Duration
	PerConnBufferBytes uint32
}

// CompiledSnapshot 封装一次编译产出的 Envoy 快照、物理分离的 AI/Edge 资源集合与资源收敛态。
type CompiledSnapshot struct {
	Cluster       string
	InstanceGroup string
	Revision      int64
	Envoy         *cachev3.Snapshot
	AIResources   map[string]cachetypes.Resource
	EdgeResources map[string]cachetypes.Resource
	Statuses      []ResourceStatus
}

type listenerEntry struct {
	port        int32
	protocol    resource.Protocol
	hostname    string
	hostName    string
	tlsSecret   *tlsv3.Secret
	httpRoute   []compiledHTTPRoute
	hasModel    bool
	mcpPaths    []string
	wasmPlugins []resource.PluginBinding
}

type compiledHTTPTarget struct {
	clusterName string
	weight      uint32
}

type compiledHTTPRoute struct {
	name           string
	routeNamespace string
	routeName      string
	pathType       resource.PathMatchType
	path           string
	targets        []compiledHTTPTarget
	requireEdge    bool
	failClosed     bool
}

type compiledUpstream struct {
	clusterName string
	network     resource.UpstreamNetwork
	caPEM       string
}

type refKey struct {
	namespace string
	name      string
}

// NormalizeOptions 为编译选项补齐缺省系统 CA、流空闲超时与单连接缓冲上限。
func NormalizeOptions(opts Options) Options {
	if opts.SystemCABundle == "" {
		opts.SystemCABundle = defaultSystemCABundle
	}

	if opts.StreamIdleTimeout <= 0 {
		opts.StreamIdleTimeout = defaultStreamIdleTimeout
	}

	if opts.PerConnBufferBytes == 0 {
		opts.PerConnBufferBytes = defaultPerConnBufferBytes
	}

	return opts
}

// DryRun 在不修改运行态缓存的前提下执行完整编译预演，拦截会导致数据面编译失败的变更。
func DryRun(snapshot resource.Snapshot, opts Options) error {
	_, err := Compile(snapshot, opts)
	return err
}

// Compile 将不可变 resource.Snapshot 编译为 Envoy Delta ADS 快照以及物理分离的 AI/Edge 快照。
// 本函数无副作用，可用于正式发布与写前 Dry-Run 预演。
func Compile(snapshot resource.Snapshot, opts Options) (*CompiledSnapshot, error) {
	opts = NormalizeOptions(opts)

	credentials := indexCredentials(snapshot.Credentials)
	backends := indexBackends(snapshot.Backends)
	aiBackends := indexAIBackends(snapshot.AIBackends)
	mcpBackends := indexMCPBackends(snapshot.MCPBackends)
	consumers := indexConsumers(snapshot.Consumers)

	var statuses []ResourceStatus
	aiResources := make(map[string]cachetypes.Resource)
	edgeResources := make(map[string]cachetypes.Resource)

	// 1. 解析并索引有效 Gateway Listeners，严格校验端口协议与 (port, hostname) 冲突，并挂载网关级 Wasm 插件。
	portEntries := make(map[int32][]*listenerEntry)
	portProtocols := make(map[int32]resource.Protocol)
	portHostnames := make(map[int32]map[string]string)
	entryLookup := make(map[string]*listenerEntry)
	tlsSecrets := make(map[string]*tlsv3.Secret)

	for i := range snapshot.Gateways {
		gw := snapshot.Gateways[i]
		gwStatus := activeStatus(gw.Meta.Version, "Gateway active")
		gwWasmPlugins := collectGatewayWasmPlugins(gw.Plugins)
		var validCount int

		for _, listener := range gw.Listeners {
			if existingProto, exists := portProtocols[listener.Port]; exists && existingProto != listener.Protocol {
				return nil, fmt.Errorf("gateway %s/%s listener %q: port %d protocol %q conflicts with existing protocol %q",
					gw.Meta.Namespace, gw.Meta.Name, listener.Name, listener.Port, listener.Protocol, existingProto)
			}

			normHost := strings.ToLower(strings.TrimSpace(listener.Hostname))
			if portHostnames[listener.Port] == nil {
				portHostnames[listener.Port] = make(map[string]string)
			}

			if prevOwner, dup := portHostnames[listener.Port][normHost]; dup {
				return nil, fmt.Errorf("gateway %s/%s listener %q: duplicate binding on port %d hostname %q (already bound by %s)",
					gw.Meta.Namespace, gw.Meta.Name, listener.Name, listener.Port, normHost, prevOwner)
			}

			// 固定 gateway/<ns>/<gw>/<listener> 前缀，确保 accesslog.HostNamespace / RouteNamespace 精准归属。
			hostName := fmt.Sprintf("gateway/%s/%s/%s", gw.Meta.Namespace, gw.Meta.Name, listener.Name)
			entry := &listenerEntry{
				port:        listener.Port,
				protocol:    listener.Protocol,
				hostname:    listener.Hostname,
				hostName:    hostName,
				wasmPlugins: slices.Clone(gwWasmPlugins),
			}

			if listener.Protocol == resource.ProtocolHTTPS {
				sec, err := resolveListenerTLS(gw.Meta.Namespace, listener, credentials)
				if err != nil {
					gwStatus = invalidStatus(gw.Meta.Version, "InvalidTLS", err.Error())
					continue
				}

				entry.tlsSecret = sec
				tlsSecrets[sec.Name] = sec
			}

			portProtocols[listener.Port] = listener.Protocol
			portHostnames[listener.Port][normHost] = hostName
			portEntries[listener.Port] = append(portEntries[listener.Port], entry)
			entryLookup[listenerRefKey(gw.Meta.Namespace, gw.Meta.Name, listener.Name)] = entry
			validCount++
		}

		if validCount == 0 && gwStatus.State == ResourceStateActive {
			gwStatus = invalidStatus(gw.Meta.Version, "NoValidListeners", "gateway has no valid listeners")
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindGateway, gw.Meta, gwStatus))
	}

	// 2. 记录自包含 Backend / AIBackend / MCPBackend 的静态凭据引用校验状态。
	for i := range snapshot.Backends {
		b := snapshot.Backends[i]
		st := activeStatus(b.Meta.Version, "Backend active")
		if _, err := resolveUpstreamCA(b.Meta.Namespace, b.TLS, credentials); err != nil {
			st = invalidStatus(b.Meta.Version, "InvalidCACredential", err.Error())
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindBackend, b.Meta, st))
	}

	for i := range snapshot.AIBackends {
		b := snapshot.AIBackends[i]
		st := activeStatus(b.Meta.Version, "AIBackend active")
		if _, err := resolveUpstreamCA(b.Meta.Namespace, b.TLS, credentials); err != nil {
			st = invalidStatus(b.Meta.Version, "InvalidCACredential", err.Error())
		} else if b.Auth != nil && b.Auth.Credential != "" {
			if _, _, _, ok := resolveUpstreamAuth(b.Meta.Namespace, b.Auth, credentials, nil); !ok {
				st = invalidStatus(b.Meta.Version, "CredentialNotFound", "referenced api_key credential is missing or invalid")
			}
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindAIBackend, b.Meta, st))
	}

	for i := range snapshot.MCPBackends {
		b := snapshot.MCPBackends[i]
		st := activeStatus(b.Meta.Version, "MCPBackend active")
		if _, err := resolveUpstreamCA(b.Meta.Namespace, b.TLS, credentials); err != nil {
			st = invalidStatus(b.Meta.Version, "InvalidCACredential", err.Error())
		} else if b.Auth != nil && b.Auth.Credential != "" {
			if _, _, _, ok := resolveUpstreamAuth(b.Meta.Namespace, b.Auth, credentials, nil); !ok {
				st = invalidStatus(b.Meta.Version, "CredentialNotFound", "referenced api_key credential is missing or invalid")
			}
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindMCPBackend, b.Meta, st))
	}

	// 3. 编译启用的账号识别规则与权威封禁名单到 EdgeResources（绝不进入 AIResources）。
	accountHosts := make(map[string]struct{}, len(snapshot.AccountRules))
	for i := range snapshot.AccountRules {
		ar := snapshot.AccountRules[i]
		resource.SetDefaultsAccountRule(&ar)
		if ar.Enabled {
			accountHosts[strings.ToLower(strings.TrimSpace(ar.Host))] = struct{}{}
			resName := fmt.Sprintf("account-rule/%s/%s", ar.Meta.Namespace, ar.Meta.Name)
			edgeResources[resName] = &aidataplanev1.Resource{
				Name: resName,
				Payload: &aidataplanev1.Resource_AccountRule{
					AccountRule: &aidataplanev1.AccountRule{
						Namespace:         ar.Meta.Namespace,
						Name:              ar.Meta.Name,
						Host:              ar.Host,
						LoginPath:         ar.LoginPath,
						PrincipalSource:   string(ar.PrincipalSource),
						ExtractorKey:      ar.ExtractorKey,
						LoginAccountField: ar.LoginAccountField,
						SessionCookieName: ar.SessionCookieName,
						SessionHeaderName: ar.SessionHeaderName,
						SessionJsonField:  ar.SessionJSONField,
						SessionTtlSeconds: ar.SessionTTLSeconds,
						FailClosed:        ar.FailureMode == resource.FailureModeFailClosed,
						RateLimit:         buildRateLimitProto(ar.RateLimit),
						Enabled:           ar.Enabled,
					},
				},
			}
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindAccountRule, ar.Meta,
			activeStatus(ar.Meta.Version, "AccountRule active")))
	}

	now := time.Now().UTC()
	for i := range snapshot.BlockedAccounts {
		ba := snapshot.BlockedAccounts[i]
		if ba.ExpiresAt != nil && !ba.ExpiresAt.After(now) {
			continue
		}

		resName := fmt.Sprintf("blocked-account/%s/%s", ba.Namespace, ba.Principal)
		protoBA := &aidataplanev1.BlockedAccount{
			Namespace: ba.Namespace,
			Principal: ba.Principal,
			Reason:    ba.Reason,
		}
		if ba.ExpiresAt != nil {
			protoBA.ExpiresAt = timestamppb.New(*ba.ExpiresAt)
		}

		edgeResources[resName] = &aidataplanev1.Resource{
			Name:    resName,
			Payload: &aidataplanev1.Resource_BlockedAccount{BlockedAccount: protoBA},
		}
	}

	// 4. 编译 HTTPRoute：支持多目标加权分流、下发 HTTPRoutePolicy 到 EdgeResources，并按两档模型决定 ext_proc 挂载。
	usedUpstreams := make(map[string]compiledUpstream)
	for i := range snapshot.HTTPRoutes {
		route := snapshot.HTTPRoutes[i]
		resource.SetDefaultsHTTPRoute(&route)

		targets := resolveGatewayEntries(route.Meta.Namespace, route.GatewayRefs, entryLookup)
		if len(targets) == 0 {
			statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindHTTPRoute, route.Meta,
				invalidStatus(route.Meta.Version, "GatewayNotFound", "no matching gateway listener found")))
			continue
		}

		requireEdge := route.RateLimit != nil
		for _, p := range route.Plugins {
			if p.Enabled && p.Runtime != resource.PluginRuntimeWasm {
				requireEdge = true
			}
		}

		if route.RateLimit != nil {
			policyName := fmt.Sprintf("http-route-policy/%s/%s", route.Meta.Namespace, route.Meta.Name)
			edgeResources[policyName] = &aidataplanev1.Resource{
				Name: policyName,
				Payload: &aidataplanev1.Resource_HttpRoutePolicy{
					HttpRoutePolicy: &aidataplanev1.HTTPRoutePolicy{
						Namespace: route.Meta.Namespace,
						RouteName: route.Meta.Name,
						RateLimit: buildRateLimitProto(route.RateLimit),
					},
				},
			}
		}

		failClosed := route.RateLimit != nil && route.RateLimit.FailureMode == resource.FailureModeFailClosed
		routeStatus := activeStatus(route.Meta.Version, "HTTPRoute active")

		for ruleIdx, rule := range route.Rules {
			var httpTargets []compiledHTTPTarget
			for _, ref := range rule.Targets {
				rk := refKey{namespace: route.Meta.Namespace, name: ref.Backend}
				b, ok := backends[rk]
				if !ok {
					routeStatus = degradedStatus(route.Meta.Version, "BackendNotFound",
						fmt.Sprintf("backend %q not found", rk.name))
					continue
				}

				caPEM, err := resolveUpstreamCA(b.Meta.Namespace, b.TLS, credentials)
				if err != nil {
					routeStatus = degradedStatus(route.Meta.Version, "InvalidCACredential", err.Error())
					continue
				}

				cName := httpBackendClusterName(b.Meta.Namespace, b.Meta.Name)
				usedUpstreams[cName] = compiledUpstream{
					clusterName: cName,
					network:     b.UpstreamNetwork,
					caPEM:       caPEM,
				}
				httpTargets = append(httpTargets, compiledHTTPTarget{
					clusterName: cName,
					weight:      uint32(max(ref.Weight, 1)),
				})
			}

			for matchIdx, match := range rule.Matches {
				for _, entry := range targets {
					entryRequiresEdge := requireEdge || hostHasAccountRule(entry.hostname, accountHosts)
					cr := compiledHTTPRoute{
						name:           fmt.Sprintf("%s/%s/%d/%d", route.Meta.Namespace, route.Meta.Name, ruleIdx, matchIdx),
						routeNamespace: route.Meta.Namespace,
						routeName:      route.Meta.Name,
						pathType:       match.Path.Type,
						path:           match.Path.Value,
						targets:        slices.Clone(httpTargets),
						requireEdge:    entryRequiresEdge,
						failClosed:     failClosed,
					}
					entry.httpRoute = append(entry.httpRoute, cr)
				}
			}
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindHTTPRoute, route.Meta, routeStatus))
	}

	// 5. 编译 ModelRoute 与 MCPRoute，并按后端身份生成 1:1 Envoy Egress Cluster 与 AI/Edge 分离资源。
	egressTargets := make(map[string]string)
	aiEntries := make(map[string]*aidataplanev1.Entry)

	for i := range snapshot.ModelRoutes {
		route := snapshot.ModelRoutes[i]
		resource.SetDefaultsModelRoute(&route)

		targets := resolveGatewayEntries(route.Meta.Namespace, route.GatewayRefs, entryLookup)
		if len(targets) == 0 {
			statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindModelRoute, route.Meta,
				invalidStatus(route.Meta.Version, "GatewayNotFound", "no matching gateway listener found")))
			continue
		}

		entryRefs := make([]*aidataplanev1.EntryReference, 0, len(targets))
		for _, entry := range targets {
			entry.hasModel = true
			aiEntries[entry.hostName] = &aidataplanev1.Entry{
				Port:     entry.port,
				HostName: entry.hostName,
				Hostname: entry.hostname,
			}
			entryRefs = append(entryRefs, &aidataplanev1.EntryReference{Port: entry.port, HostName: entry.hostName})
		}

		requireAuth := route.Authentication != nil && route.Authentication.Mode == resource.ClientAuthModeRequired
		if requireAuth {
			authzName := fmt.Sprintf("model-route-authorization/%s/%s", route.Meta.Namespace, route.Meta.Name)
			authzRes := &aidataplanev1.Resource{
				Name: authzName,
				Payload: &aidataplanev1.Resource_ModelRouteAuthorization{
					ModelRouteAuthorization: buildModelRouteAuthz(route),
				},
			}
			aiResources[authzName] = authzRes
			edgeResources[authzName] = authzRes
		}

		for ruleIdx, rule := range route.Rules {
			compiledTargets, err := compileModelTargets(
				route.Meta.Namespace, rule, aiBackends, credentials, usedUpstreams, egressTargets, aiResources,
			)
			if err != nil {
				return nil, fmt.Errorf("compile model route %s/%s rule %d: %w", route.Meta.Namespace, route.Meta.Name, ruleIdx, err)
			}

			modelRule := &aidataplanev1.ModelRule{
				EntryRefs:           entryRefs,
				Origin:              buildOrigin(route.Meta),
				RuleIndex:           uint32(ruleIdx),
				Matches:             buildModelMatches(rule.Models),
				RequireConsumerAuth: requireAuth,
				RateLimit:           buildRateLimitProto(route.RateLimit),
			}
			if len(compiledTargets) > 0 {
				modelRule.Outcome = &aidataplanev1.ModelRule_Targets{
					Targets: &aidataplanev1.ModelTargets{Targets: compiledTargets},
				}
			} else {
				modelRule.Outcome = &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}}
			}

			resName := fmt.Sprintf("model-rule/%s/%s/%d", route.Meta.Namespace, route.Meta.Name, ruleIdx)
			aiResources[resName] = &aidataplanev1.Resource{
				Name:    resName,
				Payload: &aidataplanev1.Resource_ModelRule{ModelRule: modelRule},
			}
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindModelRoute, route.Meta,
			activeStatus(route.Meta.Version, "ModelRoute active")))
	}

	for i := range snapshot.MCPRoutes {
		route := snapshot.MCPRoutes[i]
		resource.SetDefaultsMCPRoute(&route)

		targets := resolveGatewayEntries(route.Meta.Namespace, route.GatewayRefs, entryLookup)
		if len(targets) == 0 {
			statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindMCPRoute, route.Meta,
				invalidStatus(route.Meta.Version, "GatewayNotFound", "no matching gateway listener found")))
			continue
		}

		entryRefs := make([]*aidataplanev1.EntryReference, 0, len(targets))
		mcpPath := route.Path
		if mcpPath == "" {
			mcpPath = "/mcp"
		}

		for _, entry := range targets {
			if !slices.Contains(entry.mcpPaths, mcpPath) {
				entry.mcpPaths = append(entry.mcpPaths, mcpPath)
			}

			aiEntries[entry.hostName] = &aidataplanev1.Entry{
				Port:     entry.port,
				HostName: entry.hostName,
				Hostname: entry.hostname,
			}
			entryRefs = append(entryRefs, &aidataplanev1.EntryReference{Port: entry.port, HostName: entry.hostName})
		}

		mcpTargets, err := compileMCPTargets(
			route.Meta.Namespace, route.Targets, mcpBackends, credentials, usedUpstreams, egressTargets, aiResources,
		)
		if err != nil {
			return nil, fmt.Errorf("compile MCP route %s/%s: %w", route.Meta.Namespace, route.Meta.Name, err)
		}

		requireAuth := route.Authentication != nil && route.Authentication.Mode == resource.ClientAuthModeRequired
		resName := fmt.Sprintf("mcp-route/%s/%s", route.Meta.Namespace, route.Meta.Name)
		aiResources[resName] = &aidataplanev1.Resource{
			Name: resName,
			Payload: &aidataplanev1.Resource_McpRoute{
				McpRoute: &aidataplanev1.MCPRoute{
					EntryRefs:           entryRefs,
					Origin:              buildOrigin(route.Meta),
					Path:                mcpPath,
					RequireConsumerAuth: requireAuth,
					Grants:              buildMCPGrants(route.Authentication),
					Targets:             mcpTargets,
					RateLimit:           buildRateLimitProto(route.RateLimit),
				},
			},
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindMCPRoute, route.Meta,
			activeStatus(route.Meta.Version, "MCPRoute active")))
	}

	for hostName, entry := range aiEntries {
		resName := "entry/" + hostName
		aiResources[resName] = &aidataplanev1.Resource{
			Name:    resName,
			Payload: &aidataplanev1.Resource_Entry{Entry: entry},
		}
	}

	// 6. 编译 Consumer 与 ConsumerKey（非上游密钥，同时下发给 AI 与 Edge，Edge 永远不接收 Authentication）。
	for i := range snapshot.Consumers {
		c := snapshot.Consumers[i]
		resource.SetDefaultsConsumer(&c)
		if c.RateLimit != nil {
			resName := fmt.Sprintf("consumer-rate-limit/%s/%s", c.Meta.Namespace, c.Meta.Name)
			res := &aidataplanev1.Resource{
				Name: resName,
				Payload: &aidataplanev1.Resource_ConsumerRateLimit{
					ConsumerRateLimit: &aidataplanev1.ConsumerRateLimit{
						Namespace:    c.Meta.Namespace,
						ConsumerName: c.Meta.Name,
						ConsumerUid:  c.UID,
						RateLimit:    buildRateLimitProto(c.RateLimit),
					},
				},
			}
			aiResources[resName] = res
			edgeResources[resName] = res
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindConsumer, c.Meta,
			activeStatus(c.Meta.Version, "Consumer active")))
	}

	for i := range snapshot.ConsumerKeys {
		ck := snapshot.ConsumerKeys[i]
		consumer, ok := consumers[refKey{namespace: ck.Meta.Namespace, name: ck.Consumer}]
		if !ok {
			statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindConsumerKey, ck.Meta,
				invalidStatus(ck.Meta.Version, "ConsumerNotFound", "referenced consumer does not exist")))
			continue
		}

		if !ck.Enabled {
			statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindConsumerKey, ck.Meta,
				activeStatus(ck.Meta.Version, "ConsumerKey disabled")))
			continue
		}

		ckProto := &aidataplanev1.ConsumerKey{
			Namespace:    ck.Meta.Namespace,
			Name:         ck.Meta.Name,
			KeyHash:      ck.KeyHash,
			ConsumerName: consumer.Meta.Name,
			ConsumerUid:  consumer.UID,
		}
		if ck.ExpiresAt != nil {
			ckProto.ExpiresAt = timestamppb.New(*ck.ExpiresAt)
		}

		resName := fmt.Sprintf("consumer-key/%s/%s", ck.Meta.Namespace, ck.Meta.Name)
		res := &aidataplanev1.Resource{
			Name:    resName,
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: ckProto},
		}
		aiResources[resName] = res
		edgeResources[resName] = res

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindConsumerKey, ck.Meta,
			activeStatus(ck.Meta.Version, "ConsumerKey active")))
	}

	// 7. 编译 FinOps 模型定价表与月度预算策略（下发给 AI 与 Edge 共享账本核对）。
	for i := range snapshot.ModelPricings {
		mp := snapshot.ModelPricings[i]
		resource.SetDefaultsModelPricing(&mp)

		resName := fmt.Sprintf("model-pricing/%s/%s", mp.Meta.Namespace, mp.Meta.Name)
		res := &aidataplanev1.Resource{
			Name: resName,
			Payload: &aidataplanev1.Resource_ModelPricing{
				ModelPricing: &aidataplanev1.ModelPricing{
					Namespace:                   mp.Meta.Namespace,
					Provider:                    mp.Provider,
					Model:                       mp.Model,
					InputPerMillionMicros:       mp.InputPerMillionMicros,
					CachedInputPerMillionMicros: mp.CachedInputPerMillionMicros,
					OutputPerMillionMicros:      mp.OutputPerMillionMicros,
					Currency:                    mp.Currency,
				},
			},
		}
		aiResources[resName] = res
		edgeResources[resName] = res

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindModelPricing, mp.Meta,
			activeStatus(mp.Meta.Version, "ModelPricing active")))
	}

	for i := range snapshot.BudgetPolicies {
		bp := snapshot.BudgetPolicies[i]
		resource.SetDefaultsBudgetPolicy(&bp)

		consumerUID := ""
		if c, ok := consumers[refKey{namespace: bp.Meta.Namespace, name: bp.Consumer}]; ok {
			consumerUID = c.UID
		}

		if bp.Enabled {
			resName := fmt.Sprintf("budget-policy/%s/%s", bp.Meta.Namespace, bp.Meta.Name)
			res := &aidataplanev1.Resource{
				Name: resName,
				Payload: &aidataplanev1.Resource_BudgetPolicy{
					BudgetPolicy: &aidataplanev1.BudgetPolicy{
						Namespace:          bp.Meta.Namespace,
						Name:               bp.Meta.Name,
						ConsumerName:       bp.Consumer,
						ConsumerUid:        consumerUID,
						MonthlyLimitMicros: bp.MonthlyLimitMicros,
						HardLimit:          bp.HardLimit,
						AlertThresholdPct:  bp.AlertThresholdPct,
						Enabled:            bp.Enabled,
					},
				},
			}
			aiResources[resName] = res
			edgeResources[resName] = res
		}

		statuses = append(statuses, makeStatus(snapshot.Cluster, resource.KindBudgetPolicy, bp.Meta,
			activeStatus(bp.Meta.Version, "BudgetPolicy active")))
	}

	// 8. 构建 Envoy LDS / RDS / CDS / EDS / SDS 快照。
	envoySnap, err := buildEnvoySnapshot(snapshot.Revision, portEntries, usedUpstreams, egressTargets, tlsSecrets, opts)
	if err != nil {
		return nil, err
	}

	return &CompiledSnapshot{
		Cluster:       gateway.NormalizeCluster(snapshot.Cluster),
		InstanceGroup: gateway.NormalizeInstanceGroup(snapshot.InstanceGroup),
		Revision:      snapshot.Revision,
		Envoy:         envoySnap,
		AIResources:   aiResources,
		EdgeResources: edgeResources,
		Statuses:      statuses,
	}, nil
}
