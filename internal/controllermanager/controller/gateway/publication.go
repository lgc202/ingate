package gateway

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// publication 保存由同一份 Informer 事件快照得到的编译结果与状态。
type publication struct {
	gateways             []gatewayv1alpha1.Gateway
	http                 resolution
	tables               []*entryTable
	statuses             []*httpRouteStatus
	networks             map[string]*networkBackend
	authentications      map[string]*backendAuthentication
	mcpAuthentications   map[string]*backendAuthentication
	modelStatuses        []backendStatus
	mcpStatuses          []backendStatus
	mcpRoutes            []*mcpRoute
	mcpConflicts         map[client.ObjectKey]map[listenerRef]string
	certificates         map[string]*dataplane.ListenerTLSSettings
	nextCertificateCheck time.Time
	ai                   aidataplane.Config
	aiErr                error
}

type httpRouteStatus struct {
	route   *httpRoute
	parents []httpRouteParentResolution
}

// resources 保存一次拓扑编译需要的只读运行投影。
type resources struct {
	gateways    gatewayv1alpha1.GatewayList
	httpRoutes  []*httpRoute
	backends    []*networkBackend
	aiBackends  []*modelBackendBinding
	mcpBackends []*mcpBackendBinding
	modelRoutes []*modelRoute
	mcpRoutes   []*mcpRoute
}

// resolution 是本轮配置及父引用状态，不代表数据面已 ACK。
type resolution struct {
	gateways         []*gatewayv1alpha1.Gateway
	backends         []*networkBackend
	bindings         []httpRouteBinding
	gatewayConflicts []gatewayConflict
	parents          []httpRouteParentResolution
	statuses         []*httpRouteStatus
}

type listenerRef struct {
	gatewayKey   client.ObjectKey
	listenerName string
}

// listenerEntry 保存集中裁决后通过的一个入口。
type listenerEntry struct {
	origin   metav1.ObjectMeta
	listener gatewayv1alpha1.Listener
}

// entryTable 保存进入 AI ADS 的入口与有序匹配结果。
type entryTable struct {
	entry  *listenerEntry
	ai     aidataplane.Host
	models []*modelRoute
	mcps   map[string]*mcpRoute
}

func compilePublication(snapshot topologySnapshot, now time.Time, httpsSupported bool) publication {
	p := publication{
		networks:           snapshot.backends,
		mcpRoutes:          snapshot.mcpRoutes,
		authentications:    make(map[string]*backendAuthentication, len(snapshot.aiBackends)),
		mcpAuthentications: make(map[string]*backendAuthentication, len(snapshot.mcpBackends)),
	}
	for _, gateway := range snapshot.gateways {
		p.gateways = append(p.gateways, *gateway)
	}

	networks := slices.Collect(maps.Values(snapshot.backends))
	p.http = resolve(p.gateways, snapshot.httpRoutes, networks)
	p.statuses = p.http.statuses

	entries := make(map[listenerRef]*entryTable)
	for _, gateway := range p.http.gateways {
		key := client.ObjectKeyFromObject(gateway)
		for _, listener := range gateway.Spec.Listeners {
			ref := listenerRef{gatewayKey: key, listenerName: listener.Name}
			table := &entryTable{entry: &listenerEntry{origin: gateway.ObjectMeta, listener: listener}}
			entries[ref] = table
			p.tables = append(p.tables, table)
		}
	}

	p.certificates, p.nextCertificateCheck = listenerCertificates(p.tables, snapshot.secrets, now)
	bindings := p.bindBackends(snapshot, networks)
	aiGateways := activeAIGateways(p.http.gateways, p.certificates, httpsSupported)
	p.ai, p.mcpConflicts, p.aiErr = compileAIConfiguration(bindings, aiGateways, entries)

	return p
}

func activeAIGateways(
	gateways []*gatewayv1alpha1.Gateway,
	certificates map[string]*dataplane.ListenerTLSSettings,
	httpsSupported bool,
) []*gatewayv1alpha1.Gateway {
	var active []*gatewayv1alpha1.Gateway
	for _, gateway := range gateways {
		var listeners []gatewayv1alpha1.Listener
		for _, listener := range gateway.Spec.Listeners {
			if listener.Protocol == gatewayv1alpha1.ProtocolHTTPS {
				entry := listenerEntry{origin: gateway.ObjectMeta, listener: listener}
				if !httpsSupported || certificates[entry.ResourceName()] == nil {
					continue
				}
			}

			listeners = append(listeners, listener)
		}

		if len(listeners) == 0 {
			continue
		}

		filtered := *gateway
		filtered.Spec.Listeners = listeners
		active = append(active, &filtered)
	}

	return active
}

func compileAIConfiguration(
	bindings resources,
	gateways []*gatewayv1alpha1.Gateway,
	entries map[listenerRef]*entryTable,
) (aidataplane.Config, map[client.ObjectKey]map[listenerRef]string, error) {
	compiled, err := resolveAIForGateways(bindings, gateways)
	if err != nil {
		return aidataplane.Config{}, nil, err
	}

	config := compiled.buildConfig()
	for _, backend := range bindings.backends {
		if compiled.networkBackends[backend.ResourceName()] {
			config.NetworkBackends = append(config.NetworkBackends, backend.aiBackend())
		}
	}

	slices.SortFunc(config.NetworkBackends, func(a, b aidataplane.NetworkBackend) int {
		return cmp.Compare(a.Name, b.Name)
	})
	if err := aidataplane.Validate(config); err != nil {
		return aidataplane.Config{}, nil, fmt.Errorf("validate compiled AI configuration: %w", err)
	}

	byName := make(map[string]*entryTable, len(entries))
	for _, table := range entries {
		byName[table.entry.ResourceName()] = table
	}

	for _, listener := range config.Listeners {
		for _, host := range listener.Hosts {
			byName[host.Name].ai = host
		}
	}

	for _, route := range bindings.modelRoutes {
		if route.DeletionTimestamp.IsZero() {
			for _, ref := range compiled.matchingListeners(route.Namespace, route.parents) {
				entries[ref].models = append(entries[ref].models, route)
			}
		}
	}

	for _, route := range bindings.mcpRoutes {
		if route.DeletionTimestamp.IsZero() {
			key := client.ObjectKey{Namespace: route.Namespace, Name: route.Name}
			conflicts := compiled.mcpConflicts[key]
			for _, ref := range compiled.matchingListeners(route.Namespace, route.parents) {
				if conflicts[ref] != "" {
					continue
				}

				entry := entries[ref]
				if entry.mcps == nil {
					entry.mcps = make(map[string]*mcpRoute)
				}

				entry.mcps[route.ResourceName()] = route
			}
		}
	}

	return config, compiled.mcpConflicts, nil
}

func (p *publication) bindBackends(snapshot topologySnapshot, networks []*networkBackend) resources {
	result := resources{backends: networks, modelRoutes: snapshot.modelRoutes, mcpRoutes: snapshot.mcpRoutes}
	for _, backend := range snapshot.aiBackends {
		if backend.deleting {
			continue
		}

		network := p.activeNetwork(backend.networkKey)
		auth := &backendAuthentication{policy: backend.securityPolicy, secret: snapshot.secrets[backend.securityPolicy.secretKey]}
		p.authentications[backend.ResourceName()] = auth
		p.modelStatuses = append(p.modelStatuses, backendStatus{
			key: backend.key, uid: backend.uid, condition: resolvedBackendRefs(backend.generation, network, auth),
		})
		result.aiBackends = append(result.aiBackends, &modelBackendBinding{backend: backend, network: network})
	}

	for _, backend := range snapshot.mcpBackends {
		if backend.deleting {
			continue
		}

		network := p.activeNetwork(backend.networkKey)
		auth := &backendAuthentication{policy: backend.securityPolicy, secret: snapshot.secrets[backend.securityPolicy.secretKey]}
		p.mcpAuthentications[backend.ResourceName()] = auth
		p.mcpStatuses = append(p.mcpStatuses, backendStatus{
			key: backend.key, uid: backend.uid, condition: resolvedBackendRefs(backend.generation, network, auth),
		})
		result.mcpBackends = append(result.mcpBackends, &mcpBackendBinding{backend: backend, network: network})
	}

	return result
}

func (p publication) activeNetwork(key client.ObjectKey) *networkBackend {
	backend := p.networks[path.Join(key.Namespace, key.Name)]
	if backend == nil || backend.deleting {
		return nil
	}

	return backend
}

func (p publication) httpConfig() dataplane.Config {
	var config dataplane.Config
	secure := make(map[string]bool)
	for _, table := range p.tables {
		if table.entry.listener.Protocol == gatewayv1alpha1.ProtocolHTTPS {
			secure[table.entry.ResourceName()] = true
		}
	}

	used := make(map[string]bool)
	for _, listener := range compileHTTPListeners(p.http) {
		hosts := listener.Hosts[:0]
		for _, host := range listener.Hosts {
			host.TLS = p.certificates[host.Name]
			if host.TLS == nil && secure[host.Name] {
				continue
			}

			hosts = append(hosts, host)
			for _, route := range host.Routes {
				used[route.BackendName] = true
			}
		}

		if len(hosts) != 0 {
			listener.Hosts = hosts
			config.Listeners = append(config.Listeners, listener)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(used)) {
		if backend := p.networks[name]; backend != nil {
			config.Backends = append(config.Backends, backend.httpBackend())
		}
	}

	return config
}

func listenerCertificates(
	tables []*entryTable,
	secrets map[string]*credentialSecret,
	now time.Time,
) (map[string]*dataplane.ListenerTLSSettings, time.Time) {
	certificates := make(map[string]*dataplane.ListenerTLSSettings)
	var nextCheck time.Time
	for _, table := range tables {
		entry := table.entry
		listener := entry.listener
		if listener.TLS == nil || len(listener.TLS.CertificateRefs) != 1 {
			continue
		}

		name := path.Join(entry.origin.Namespace, listener.TLS.CertificateRefs[0].Name)
		secret := secrets[name]
		if secret == nil || secret.leaf == nil || !now.Before(secret.notAfter) ||
			secret.leaf.VerifyHostname(listener.Hostname) != nil {
			continue
		}

		checkAt := secret.notAfter
		if now.Before(secret.notBefore) {
			checkAt = secret.notBefore
		} else {
			certificates[entry.ResourceName()] = secret.tls
		}

		if nextCheck.IsZero() || checkAt.Before(nextCheck) {
			nextCheck = checkAt
		}
	}

	return certificates, nextCheck
}

// resolve 就地排序本轮快照拥有的 HTTPRoute 切片；引用失效不移除路径匹配。
func resolve(
	gateways []gatewayv1alpha1.Gateway,
	routes []*httpRoute,
	backends []*networkBackend,
) resolution {
	slices.SortFunc(routes, func(a, b *httpRoute) int { return compareMeta(a.ObjectMeta, b.ObjectMeta) })

	var result resolution
	result.selectGateways(gateways)
	result.selectHTTPRoutes(routes, backends)

	return result
}

func compareMeta(a, b metav1.ObjectMeta) int {
	if order := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); order != 0 {
		return order
	}

	if order := cmp.Compare(a.Namespace, b.Namespace); order != 0 {
		return order
	}

	return cmp.Compare(a.Name, b.Name)
}

// ResourceName 与数据面协议中的 Gateway Listener 名称一致。
func (e *listenerEntry) ResourceName() string {
	return path.Join("gateway", e.origin.Namespace, e.origin.Name, "listener", e.listener.Name)
}
