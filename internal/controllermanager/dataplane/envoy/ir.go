package envoy

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type resourceKind uint8

const (
	publicListener resourceKind = iota
	publicRoutes
	publicAIEntry
	backendCluster
	listenerSecret
	ingressCluster
	egressListener
	egressRoutes
	alsCluster
	rlsCluster
)

type resourceKey struct {
	kind resourceKind
	name string
	port int32
}

// resourceIR 将每种 Envoy IR 的数据、编译逻辑与产出 xDS 键内聚在同一具体类型上。
type resourceIR interface {
	compile(p *Publisher, name string) ([]cachetypes.Resource, error)
	outputKeys(name string) []outputKey
}

type listenerIR struct {
	listener dataplane.Listener
}

type publicRouteIR struct {
	port   int32
	hosts  []dataplane.Host
	secure bool
	ai     map[string]*ingressEntry
}

type ingressEntry struct {
	model bool
	mcp   []string
}

type backendIR struct {
	backend dataplane.Backend
	http    bool
	ai      bool
}

type tlsSecretIR struct {
	secret dataplane.ListenerTLSSettings
}

type ingressClusterIR struct{}

type egressListenerIR struct{}

type egressRoutesIR struct {
	targets []egressTarget
}

type alsClusterIR struct{}

type rlsClusterIR struct{}

type egressTarget struct {
	name    string
	backend string
}

func (r *listenerIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	options := publicHTTPOptions{accessLogEnabled: p.accessLogSocket != ""}
	if p.policySocket != "" {
		var err error
		options.rateLimitFilters, err = newRateLimitFilters(p.rlsOpen, p.rlsClosed)
		if err != nil {
			return nil, err
		}
	}

	if isHTTPS(r.listener) {
		return singleResource(newHTTPSListener(r.listener, options))
	}

	return singleResource(newListener(r.listener.Port, options))
}

func (*listenerIR) outputKeys(name string) []outputKey {
	return []outputKey{{resourcev3.ListenerType, "listener/" + name}}
}

func (r *publicRouteIR) compile(p *Publisher, name string) ([]cachetypes.Resource, error) {
	return singleResource(p.compilePublicRoute(name, r))
}

func (*publicRouteIR) outputKeys(name string) []outputKey {
	return []outputKey{{resourcev3.RouteType, name}}
}

func (*ingressEntry) compile(*Publisher, string) ([]cachetypes.Resource, error) {
	return nil, nil
}

func (*ingressEntry) outputKeys(string) []outputKey {
	return nil
}

func (r *backendIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	cluster, endpoints, err := newCluster(r.backend, p.systemCABundle)
	if err != nil {
		return nil, err
	}

	resources := []cachetypes.Resource{cluster}
	if cluster.GetType() == clusterv3.Cluster_EDS {
		resources = append(resources, endpoints)
	}

	return resources, nil
}

func (*backendIR) outputKeys(name string) []outputKey {
	cluster := clusterName(name)
	return []outputKey{{resourcev3.ClusterType, cluster}, {resourcev3.EndpointType, cluster}}
}

func (r *tlsSecretIR) compile(*Publisher, string) ([]cachetypes.Resource, error) {
	return []cachetypes.Resource{newTLSSecret(r.secret)}, nil
}

func (*tlsSecretIR) outputKeys(name string) []outputKey {
	return []outputKey{{resourcev3.SecretType, name}}
}

func (ingressClusterIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	return []cachetypes.Resource{newSocketCluster(aiIngressCluster, p.aiIngressSocket, 5*time.Second, nil)}, nil
}

func (ingressClusterIR) outputKeys(string) []outputKey {
	return []outputKey{{resourcev3.ClusterType, aiIngressCluster}}
}

func (egressListenerIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	return singleResource(newAIListener(p.aiEgressSocket))
}

func (egressListenerIR) outputKeys(string) []outputKey {
	return []outputKey{{resourcev3.ListenerType, aiEgressName}}
}

func (r egressRoutesIR) compile(*Publisher, string) ([]cachetypes.Resource, error) {
	routes := make([]*routev3.Route, 0, len(r.targets)+1)
	for _, target := range r.targets {
		routes = append(routes, newAIEgressRoute(target.name, clusterName(target.backend)))
	}

	return []cachetypes.Resource{newAIEgressRoutes(routes)}, nil
}

func (egressRoutesIR) outputKeys(string) []outputKey {
	return []outputKey{{resourcev3.RouteType, aiEgressName}}
}

func (alsClusterIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	return singleResource(newGRPCSocketCluster(accessLogCluster, p.accessLogSocket, 3*time.Second))
}

func (alsClusterIR) outputKeys(string) []outputKey {
	return []outputKey{{resourcev3.ClusterType, accessLogCluster}}
}

func (rlsClusterIR) compile(p *Publisher, _ string) ([]cachetypes.Resource, error) {
	return singleResource(newGRPCSocketCluster(policyCluster, p.policySocket, p.rlsConnect))
}

func (rlsClusterIR) outputKeys(string) []outputKey {
	return []outputKey{{resourcev3.ClusterType, policyCluster}}
}

func (p *Publisher) setHTTP(desired map[resourceKey]resourceIR, config dataplane.Config) {
	for key, current := range desired {
		switch key.kind {
		case publicListener, publicRoutes, listenerSecret, alsCluster, rlsCluster:
			delete(desired, key)
		case backendCluster:
			backend := current.(*backendIR)
			if !backend.ai {
				delete(desired, key)
				continue
			}

			desired[key] = &backendIR{backend: backend.backend, ai: true}
		}
	}

	for _, listener := range config.Listeners {
		port := strconv.Itoa(int(listener.Port))
		routes := ownListener(listener)
		shape := dataplane.Listener{Port: listener.Port}
		for _, host := range listener.Hosts {
			if host.TLS == nil {
				continue
			}

			key := resourceKey{kind: listenerSecret, name: host.TLS.Name}
			desired[key] = &tlsSecretIR{secret: *host.TLS}
			shape.Hosts = append(shape.Hosts, dataplane.Host{Hostname: host.Hostname, TLS: &dataplane.ListenerTLSSettings{Name: host.TLS.Name}})
		}

		if isHTTPS(routes) {
			for i := range routes.Hosts {
				host := &routes.Hosts[i]
				key := resourceKey{kind: publicRoutes, name: httpsRouteName(routes.Port, host.Hostname)}
				desired[key] = publicRoute(desired, routes.Port, routes.Hosts[i:i+1], true)
			}
		} else {
			key := resourceKey{kind: publicRoutes, name: routeName(routes.Port)}
			desired[key] = publicRoute(desired, routes.Port, routes.Hosts, false)
		}

		desired[resourceKey{kind: publicListener, name: port}] = &listenerIR{listener: shape}
	}

	if p.accessLogSocket != "" && len(config.Listeners) != 0 {
		desired[resourceKey{kind: alsCluster}] = alsClusterIR{}
	}

	if p.policySocket != "" {
		desired[resourceKey{kind: rlsCluster}] = rlsClusterIR{}
	}

	for _, backend := range config.Backends {
		key := resourceKey{kind: backendCluster, name: backend.Name}
		next := &backendIR{backend: ownBackend(backend), http: true}
		if current, ok := desired[key].(*backendIR); ok {
			next.ai = current.ai
		}

		desired[key] = next
	}
}

func (p *Publisher) setAI(desired map[resourceKey]resourceIR, config aidataplane.Config) error {
	for key, current := range desired {
		switch key.kind {
		case publicAIEntry, ingressCluster, egressListener, egressRoutes:
			delete(desired, key)
		case backendCluster:
			backend := current.(*backendIR)
			if !backend.http {
				delete(desired, key)
				continue
			}

			desired[key] = &backendIR{backend: backend.backend, http: true}
		}
	}

	usedBindings := make(map[string]bool)
	mcpNetworks := make(map[string]bool)
	for _, listener := range config.Listeners {
		for _, host := range listener.Hosts {
			entry := ingressForHost(host)
			if entry.model || len(entry.mcp) != 0 {
				key := resourceKey{kind: publicAIEntry, name: host.Name, port: listener.Port}
				desired[key] = &entry
				desired[resourceKey{kind: ingressCluster}] = ingressClusterIR{}
			}

			for _, route := range host.ModelRoutes {
				for _, target := range route.Targets {
					if target.BackendName != "" {
						usedBindings[target.BackendName] = true
					}
				}
			}

			for _, route := range host.MCPRoutes {
				for _, target := range route.Targets {
					if target.BackendName != "" {
						mcpNetworks[target.BackendName] = true
					}
				}
			}
		}
	}

	if _, hasIngress := desired[resourceKey{kind: ingressCluster}]; hasIngress && p.aiIngressSocket == "" {
		return errors.New("AI ingress socket is required")
	}

	for key, current := range desired {
		if route, ok := current.(*publicRouteIR); ok {
			desired[key] = publicRoute(desired, route.port, route.hosts, route.secure)
		}
	}

	networks := make(map[string]aidataplane.NetworkBackend, len(config.NetworkBackends))
	for _, network := range config.NetworkBackends {
		networks[network.Name] = network
	}

	targets, err := bindEgress(config.Backends, networks, usedBindings, mcpNetworks)
	if err != nil {
		return err
	}

	if len(targets) == 0 {
		return nil
	}

	if p.aiEgressSocket == "" {
		return errors.New("AI egress socket is required")
	}

	desired[resourceKey{kind: egressListener}] = egressListenerIR{}
	desired[resourceKey{kind: egressRoutes}] = egressRoutesIR{targets: targets}
	for _, target := range targets {
		key := resourceKey{kind: backendCluster, name: target.backend}
		if current, ok := desired[key].(*backendIR); ok && current.ai {
			continue
		}

		next := &backendIR{backend: networkBackend(networks[target.backend]), ai: true}
		if current, ok := desired[key].(*backendIR); ok {
			next.http = current.http
		}

		desired[key] = next
	}

	return nil
}

func publicRoute(desired map[resourceKey]resourceIR, port int32, hosts []dataplane.Host, secure bool) *publicRouteIR {
	route := &publicRouteIR{port: port, hosts: hosts, secure: secure}
	for _, host := range hosts {
		entry, ok := desired[resourceKey{kind: publicAIEntry, name: host.Name, port: port}].(*ingressEntry)
		if !ok {
			continue
		}

		if route.ai == nil {
			route.ai = make(map[string]*ingressEntry)
		}

		route.ai[host.Name] = entry
	}

	return route
}

func bindEgress(
	backends []aidataplane.Backend,
	networks map[string]aidataplane.NetworkBackend,
	bindings, mcp map[string]bool,
) ([]egressTarget, error) {
	var targets []egressTarget
	for _, backend := range backends {
		if !bindings[backend.Name] {
			continue
		}

		name, err := aidataplane.ModelTargetName(backend, networks[backend.NetworkBackendName])
		if err != nil {
			return nil, err
		}

		targets = append(targets, egressTarget{name: name, backend: backend.NetworkBackendName})
	}

	for _, network := range slices.Sorted(maps.Keys(mcp)) {
		name, err := aidataplane.MCPTargetName(networks[network])
		if err != nil {
			return nil, err
		}

		targets = append(targets, egressTarget{name: name, backend: network})
	}

	return targets, nil
}

func ingressForHost(host aidataplane.Host) ingressEntry {
	entry := ingressEntry{model: len(host.ModelRoutes) != 0}
	seen := make(map[string]bool)
	for _, route := range host.MCPRoutes {
		if !seen[route.Path] {
			entry.mcp = append(entry.mcp, route.Path)
			seen[route.Path] = true
		}
	}

	return entry
}

func ownListener(listener dataplane.Listener) dataplane.Listener {
	listener.Hosts = slices.Clone(listener.Hosts)
	for i := range listener.Hosts {
		host := &listener.Hosts[i]
		host.Routes = slices.Clone(host.Routes)
		for j := range host.Routes {
			if limit := host.Routes[j].RateLimit; limit != nil {
				owned := *limit
				owned.Rules = slices.Clone(limit.Rules)
				host.Routes[j].RateLimit = &owned
			}
		}

		if host.TLS != nil {
			host.TLS = &dataplane.ListenerTLSSettings{Name: host.TLS.Name}
		}
	}

	return listener
}

func ownBackend(backend dataplane.Backend) dataplane.Backend {
	backend.Endpoints = slices.Clone(backend.Endpoints)
	if backend.TLS != nil {
		backend.TLS = new(*backend.TLS)
	}

	return backend
}

func networkBackend(network aidataplane.NetworkBackend) dataplane.Backend {
	backend := dataplane.Backend{Name: network.Name, Endpoints: make([]dataplane.Endpoint, len(network.Endpoints))}
	for i, endpoint := range network.Endpoints {
		backend.Endpoints[i] = dataplane.Endpoint{Address: endpoint.Address, Port: endpoint.Port, Weight: endpoint.Weight}
	}

	if network.TLS != nil {
		backend.TLS = &dataplane.BackendTLSSettings{SNI: network.TLS.SNI}
	}

	return backend
}
