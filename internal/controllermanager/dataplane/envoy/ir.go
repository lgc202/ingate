package envoy

import (
	"errors"
	"maps"
	"slices"
	"strconv"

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

type resourceIR struct {
	listener *dataplane.Listener
	routes   *publicRouteIR
	ingress  *ingressEntry
	backend  *backendIR
	secret   *dataplane.ListenerTLSSettings
	targets  []egressTarget
}

type backendIR struct {
	backend dataplane.Backend
	http    bool
	ai      bool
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

type egressTarget struct {
	name    string
	backend string
}

func (p *Publisher) setHTTP(desired map[resourceKey]resourceIR, config dataplane.Config) {
	for key, current := range desired {
		switch key.kind {
		case publicListener, publicRoutes, listenerSecret, alsCluster, rlsCluster:
			delete(desired, key)
		case backendCluster:
			if !current.backend.ai {
				delete(desired, key)
				continue
			}

			current.backend = &backendIR{backend: current.backend.backend, ai: true}
			desired[key] = current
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
			desired[key] = resourceIR{secret: new(*host.TLS)}
			shape.Hosts = append(shape.Hosts, dataplane.Host{Hostname: host.Hostname, TLS: &dataplane.ListenerTLSSettings{Name: host.TLS.Name}})
		}

		if isHTTPS(routes) {
			for i := range routes.Hosts {
				host := &routes.Hosts[i]
				key := resourceKey{kind: publicRoutes, name: httpsRouteName(routes.Port, host.Hostname)}
				desired[key] = resourceIR{routes: publicRoute(desired, routes.Port, routes.Hosts[i:i+1], true)}
			}
		} else {
			key := resourceKey{kind: publicRoutes, name: routeName(routes.Port)}
			desired[key] = resourceIR{routes: publicRoute(desired, routes.Port, routes.Hosts, false)}
		}

		desired[resourceKey{kind: publicListener, name: port}] = resourceIR{listener: &shape}
	}

	if p.accessLogSocket != "" && len(config.Listeners) != 0 {
		desired[resourceKey{kind: alsCluster}] = resourceIR{}
	}

	if p.policySocket != "" {
		desired[resourceKey{kind: rlsCluster}] = resourceIR{}
	}

	for _, backend := range config.Backends {
		key := resourceKey{kind: backendCluster, name: backend.Name}
		next := &backendIR{backend: ownBackend(backend), http: true}
		if current := desired[key].backend; current != nil {
			next.ai = current.ai
		}

		desired[key] = resourceIR{backend: next}
	}
}

func (p *Publisher) setAI(desired map[resourceKey]resourceIR, config aidataplane.Config) error {
	for key, current := range desired {
		switch key.kind {
		case publicAIEntry, ingressCluster, egressListener, egressRoutes:
			delete(desired, key)
		case backendCluster:
			if !current.backend.http {
				delete(desired, key)
				continue
			}

			desired[key] = resourceIR{backend: &backendIR{backend: current.backend.backend, http: true}}
		}
	}

	usedBindings := make(map[string]bool)
	mcpNetworks := make(map[string]bool)
	for _, listener := range config.Listeners {
		for _, host := range listener.Hosts {
			entry := ingressForHost(host)
			if entry.model || len(entry.mcp) != 0 {
				key := resourceKey{kind: publicAIEntry, name: host.Name, port: listener.Port}
				desired[key] = resourceIR{ingress: &entry}
				desired[resourceKey{kind: ingressCluster}] = resourceIR{}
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
		if key.kind == publicRoutes {
			route := current.routes
			desired[key] = resourceIR{routes: publicRoute(desired, route.port, route.hosts, route.secure)}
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

	desired[resourceKey{kind: egressListener}] = resourceIR{}
	desired[resourceKey{kind: egressRoutes}] = resourceIR{targets: targets}
	for _, target := range targets {
		key := resourceKey{kind: backendCluster, name: target.backend}
		if current := desired[key].backend; current != nil && current.ai {
			continue
		}

		next := &backendIR{backend: networkBackend(networks[target.backend]), ai: true}
		if current := desired[key].backend; current != nil {
			next.http = current.http
		}

		desired[key] = resourceIR{backend: next}
	}

	return nil
}

func publicRoute(desired map[resourceKey]resourceIR, port int32, hosts []dataplane.Host, secure bool) *publicRouteIR {
	route := &publicRouteIR{port: port, hosts: hosts, secure: secure}
	for _, host := range hosts {
		entry := desired[resourceKey{kind: publicAIEntry, name: host.Name, port: port}].ingress
		if entry == nil {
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
