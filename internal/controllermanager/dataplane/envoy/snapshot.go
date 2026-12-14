package envoy

import (
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type outputKey struct {
	typeURL resourcev3.Type
	name    string
}

// compileSnapshot 从上一个原生快照借用未变化的消息和版本，只编码发生变化的 IR 键。
func (p *Publisher) compileSnapshot(
	current cachev3.ResourceSnapshot,
	changes []dataplane.IRUpdate[resourceKey, resourceIR],
) (*cachev3.Snapshot, error) {
	updates := make(map[resourcev3.Type]map[string]cachetypes.Resource)
	for _, change := range changes {
		for _, key := range outputKeys(change.Key) {
			addResourceUpdate(updates, key, nil)
		}
	}

	for _, change := range changes {
		if change.Delete {
			continue
		}

		resources, err := p.compile(change.Key, change.Value)
		if err != nil {
			return nil, fmt.Errorf("compile Envoy IR %q: %w", change.Key.name, err)
		}

		for _, resource := range resources {
			typeURL := "type.googleapis.com/" + string(resource.ProtoReflect().Descriptor().FullName())
			key := outputKey{typeURL: typeURL, name: cachev3.GetResourceName(resource)}
			addResourceUpdate(updates, key, resource)
		}
	}

	next := &cachev3.Snapshot{VersionMap: make(map[string]map[string]string)}
	for typ := range next.Resources {
		typeURL, err := cachev3.GetResponseTypeURL(cachetypes.ResponseType(typ))
		if err != nil {
			return nil, err
		}

		var previous cachev3.Resources
		var versions map[string]string
		if current != nil {
			previous = cachev3.Resources{
				Items:   current.GetResourcesAndTTL(typeURL),
				Version: current.GetVersion(typeURL),
			}
			versions = current.GetVersionMap(typeURL)
		}

		group, groupVersions, err := updateResourceGroup(previous, versions, updates[typeURL])
		if err != nil {
			return nil, err
		}

		next.Resources[typ] = group
		next.VersionMap[typeURL] = groupVersions
	}

	return next, nil
}

func (p *Publisher) compile(key resourceKey, value resourceIR) ([]cachetypes.Resource, error) {
	switch key.kind {
	case publicListener:
		options := publicHTTPOptions{accessLogEnabled: p.accessLogSocket != ""}
		if p.policySocket != "" {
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
		return singleResource(newGRPCSocketCluster(policyCluster, p.policySocket, p.rlsConnect))
	default:
		return nil, fmt.Errorf("unsupported Envoy IR kind %d", key.kind)
	}
}

func (p *Publisher) compilePublicRoute(name string, input *publicRouteIR) (*routev3.RouteConfiguration, error) {
	if p.policySocket == "" {
		for _, host := range input.hosts {
			for _, route := range host.Routes {
				if limit := route.RateLimit; limit != nil {
					return nil, fmt.Errorf("HTTPRoute %q has spec.rateLimit but policy socket is not configured", limit.Namespace+"/"+limit.Name)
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
			for _, path := range []string{
				aidataplane.ModelChatCompletionsPath,
				aidataplane.ModelResponsesPath,
				aidataplane.ModelMessagesPath,
				aidataplane.ModelListPath,
			} {
				routes = append(routes, newAIIngressRoute(ingressRoute{
					port:      input.port,
					host:      host.Name,
					path:      path,
					protocol:  "model",
					accessLog: p.accessLogSocket != "" && path != aidataplane.ModelListPath,
				}))
			}
		}

		for _, path := range entry.mcp {
			routes = append(routes, newAIIngressRoute(ingressRoute{
				port:      input.port,
				host:      host.Name,
				path:      path,
				protocol:  "mcp",
				scheme:    scheme,
				accessLog: p.accessLogSocket != "",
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
		return []outputKey{{resourcev3.ClusterType, policyCluster}}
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

func addResourceUpdate(updates map[resourcev3.Type]map[string]cachetypes.Resource, key outputKey, item cachetypes.Resource) {
	if updates[key.typeURL] == nil {
		updates[key.typeURL] = make(map[string]cachetypes.Resource)
	}

	updates[key.typeURL][key.name] = item
}

func updateResourceGroup(
	previous cachev3.Resources,
	versions map[string]string,
	updates map[string]cachetypes.Resource,
) (cachev3.Resources, map[string]string, error) {
	if len(updates) == 0 && versions != nil {
		return previous, versions, nil
	}

	items := make(map[string]cachetypes.ResourceWithTTL, len(previous.Items))
	maps.Copy(items, previous.Items)
	next := make(map[string]string, len(versions))
	maps.Copy(next, versions)
	for name, resource := range updates {
		if resource == nil {
			delete(items, name)
			delete(next, name)
			continue
		}

		if proto.Equal(items[name].Resource, resource) {
			continue
		}

		encoded, err := cachev3.MarshalResource(resource)
		if err != nil {
			return cachev3.Resources{}, nil, fmt.Errorf("encode Envoy resource %q: %w", name, err)
		}

		next[name] = cachev3.HashResource(encoded)
		items[name] = cachetypes.ResourceWithTTL{Resource: resource}
	}

	return cachev3.Resources{Items: items, Version: resourceVersion(next)}, next, nil
}

// resourceVersion 聚合类型级诊断版本；Delta 差异仍依据原生逐资源版本，不重复序列化消息。
func resourceVersion(versions map[string]string) string {
	var data []byte
	for _, name := range slices.Sorted(maps.Keys(versions)) {
		version := versions[name]
		data = binary.AppendUvarint(data, uint64(len(name)))
		data = append(data, name...)
		data = binary.AppendUvarint(data, uint64(len(version)))
		data = append(data, version...)
	}

	return cachev3.HashResource(data)
}
