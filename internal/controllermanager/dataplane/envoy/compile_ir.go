package envoy

import (
	"fmt"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type outputKey struct {
	typeURL resourcev3.Type
	name    string
}

func (p *Publisher) compile(key resourceKey, value resourceIR) ([]cachetypes.Resource, error) {
	switch key.kind {
	case publicListener:
		options := publicHTTPOptions{accessLogEnabled: p.accessLogSocket != ""}
		if p.policyRLSSocket != "" {
			var err error
			options.rateLimitFilters, err = newRateLimitFilters(p.rlsOpen, p.rlsClosed)
			if err != nil {
				return nil, err
			}
		}

		if isHTTPS(*value.listener) {
			return singleResource(newHTTPSListener(*value.listener, options))
		}

		return singleResource(newListener(value.listener.Port, options))
	case publicRoutes:
		return singleResource(p.compilePublicRoute(key.name, value.routes))
	case publicAIEntry:
		return nil, nil
	case backendCluster:
		cluster, endpoints, err := newCluster(value.backend.backend, p.systemCABundle)
		if err != nil {
			return nil, err
		}

		resources := []cachetypes.Resource{cluster}
		if cluster.GetType() == clusterv3.Cluster_EDS {
			resources = append(resources, endpoints)
		}

		return resources, nil
	case listenerSecret:
		return []cachetypes.Resource{newTLSSecret(*value.secret)}, nil
	case ingressCluster:
		return []cachetypes.Resource{newSocketCluster(aiIngressCluster, p.aiIngressSocket, 5*time.Second, nil)}, nil
	case egressListener:
		return singleResource(newAIListener(p.aiEgressSocket))
	case egressRoutes:
		routes := make([]*routev3.Route, 0, len(value.targets)+1)
		for _, target := range value.targets {
			routes = append(routes, newAIEgressRoute(target.name, clusterName(target.backend)))
		}

		return []cachetypes.Resource{newAIEgressRoutes(routes)}, nil
	case alsCluster:
		return singleResource(newGRPCSocketCluster(accessLogCluster, p.accessLogSocket, 3*time.Second))
	case rlsCluster:
		return singleResource(newGRPCSocketCluster(policyRLSCluster, p.policyRLSSocket, p.rlsConnect))
	default:
		return nil, fmt.Errorf("unsupported Envoy IR kind %d", key.kind)
	}
}

func (p *Publisher) compilePublicRoute(name string, input *publicRouteIR) (*routev3.RouteConfiguration, error) {
	if p.policyRLSSocket == "" {
		for _, host := range input.hosts {
			for _, route := range host.Routes {
				if limit := route.RateLimit; limit != nil {
					return nil, fmt.Errorf("HTTPRoute %q has spec.rateLimit but --policy-rls-socket is not configured", limit.Namespace+"/"+limit.Name)
				}
			}
		}
	}

	config, err := newNamedRouteConfiguration(name, input.hosts)
	if err != nil {
		return nil, err
	}

	scheme := "http"
	if input.secure {
		scheme = "https"
	}

	for _, host := range config.VirtualHosts {
		entry := input.ai[host.Name]
		if entry == nil {
			continue
		}

		var routes []*routev3.Route
		if entry.model {
			for _, path := range []string{aidataplane.ModelChatCompletionsPath, aidataplane.ModelResponsesPath, aidataplane.ModelListPath} {
				routes = append(routes, newAIIngressRoute(ingressRoute{
					port: input.port, host: host.Name, path: path, protocol: "model",
					accessLog: p.accessLogSocket != "" && path != aidataplane.ModelListPath,
				}))
			}
		}

		for _, path := range entry.mcp {
			routes = append(routes, newAIIngressRoute(ingressRoute{
				port: input.port, host: host.Name, path: path, protocol: "mcp", scheme: scheme, accessLog: p.accessLogSocket != "",
			}))
		}

		host.Routes = append(routes, host.Routes...)
	}

	if input.secure {
		config.VirtualHosts = append(config.VirtualHosts, misdirectedHost())
	}

	return config, nil
}

func outputKeys(key resourceKey) []outputKey {
	switch key.kind {
	case publicListener:
		return []outputKey{{resourcev3.ListenerType, "listener/" + key.name}}
	case publicRoutes:
		return []outputKey{{resourcev3.RouteType, key.name}}
	case backendCluster:
		name := clusterName(key.name)
		return []outputKey{{resourcev3.ClusterType, name}, {resourcev3.EndpointType, name}}
	case listenerSecret:
		return []outputKey{{resourcev3.SecretType, key.name}}
	case ingressCluster:
		return []outputKey{{resourcev3.ClusterType, aiIngressCluster}}
	case egressListener:
		return []outputKey{{resourcev3.ListenerType, aiEgressName}}
	case egressRoutes:
		return []outputKey{{resourcev3.RouteType, aiEgressName}}
	case alsCluster:
		return []outputKey{{resourcev3.ClusterType, accessLogCluster}}
	case rlsCluster:
		return []outputKey{{resourcev3.ClusterType, policyRLSCluster}}
	default:
		return nil
	}
}

func isHTTPS(listener dataplane.Listener) bool {
	return len(listener.Hosts) > 0 && listener.Hosts[0].TLS != nil
}

func singleResource[T cachetypes.Resource](resource T, err error) ([]cachetypes.Resource, error) {
	if err != nil {
		return nil, err
	}

	return []cachetypes.Resource{resource}, nil
}
