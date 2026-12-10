package gateway

import (
	"path"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// resourceFixtures 保留 API 对象，编译测试显式转换对象结果和引用绑定。
type resourceFixtures struct {
	gateways     gatewayv1alpha1.GatewayList
	httpRoutes   gatewayv1alpha1.HTTPRouteList
	backends     gatewayv1alpha1.BackendList
	aiBackends   gatewayv1alpha1.AIBackendList
	modelRoutes  gatewayv1alpha1.ModelRouteList
	mcpRoutes    gatewayv1alpha1.MCPRouteList
	mcpBackends  gatewayv1alpha1.MCPBackendList
	secrets      corev1.SecretList
	consumers    gatewayv1alpha1.ConsumerList
	consumerKeys gatewayv1alpha1.ConsumerKeyList
}

func (f resourceFixtures) compiled() resources {
	compiled := resources{
		gateways:    f.gateways,
		httpRoutes:  compileTestObjects(f.httpRoutes.Items, compileHTTPRoute),
		backends:    compileTestBackends(f.backends.Items),
		modelRoutes: compileTestObjects(f.modelRoutes.Items, compileModelRoute),
		mcpRoutes:   compileTestObjects(f.mcpRoutes.Items, compileMCPRoute),
	}
	for _, backend := range compileTestObjects(f.aiBackends.Items, compileModelBackend) {
		binding := &modelBackendBinding{backend: backend}
		for _, network := range compiled.backends {
			if backend.networkKey == network.key && !backend.deleting && !network.deleting {
				binding.network = network
			}
		}

		compiled.aiBackends = append(compiled.aiBackends, binding)
	}

	for _, backend := range compileTestObjects(f.mcpBackends.Items, compileMCPBackend) {
		binding := &mcpBackendBinding{backend: backend}
		for _, network := range compiled.backends {
			if backend.networkKey == network.key && !backend.deleting && !network.deleting {
				binding.network = network
			}
		}

		compiled.mcpBackends = append(compiled.mcpBackends, binding)
	}

	return compiled
}

// setTestResources 在 Reconcile 的只读集合边界注入完整结果，不启动 Informer。
// 对象转换、动态依赖和实际 Source 生命周期由独立测试覆盖。
func setTestResources(t *testing.T, reconciler *Reconciler, fixtures resourceFixtures) {
	t.Helper()
	source := newCompilationSource(nil)
	loadTestObjects(source.gateways, fixtures.gateways.Items, projectGateway)
	loadTestObjects(source.httpRoutes, fixtures.httpRoutes.Items, compileHTTPRoute)
	loadTestObjects(source.backends, fixtures.backends.Items, compileNetworkBackend)
	loadTestObjects(source.aiBackends, fixtures.aiBackends.Items, compileModelBackend)
	loadTestObjects(source.modelRoutes, fixtures.modelRoutes.Items, compileModelRoute)
	loadTestObjects(source.mcpRoutes, fixtures.mcpRoutes.Items, compileMCPRoute)
	loadTestObjects(source.mcpBackends, fixtures.mcpBackends.Items, compileMCPBackend)
	loadTestObjects(source.secrets, fixtures.secrets.Items, compileCredentialSecret)
	loadTestObjects(source.consumers, fixtures.consumers.Items, projectConsumer)
	loadTestObjects(source.consumerKeys, fixtures.consumerKeys.Items, compileConsumerKey)
	reconciler.sources = source
}

func loadTestObjects[T any, P interface {
	*T
	client.Object
}, R any](destination map[string]*R, objects []T, compile func(P) *R) {
	for i := range objects {
		object := P(&objects[i])
		destination[path.Join(object.GetNamespace(), object.GetName())] = compile(object)
	}
}

func (s *compilationSource) readPublication() publication {
	return compilePublication(s.snapshot(), time.Now())
}

func (p publication) aiConfig() (aidataplane.Config, error) {
	return p.ai, p.aiErr
}

func compileTestObjects[T, R any](objects []T, compile func(*T) *R) []*R {
	var compiled []*R
	for i := range objects {
		compiled = append(compiled, compile(&objects[i]))
	}

	return compiled
}

func compileTestBackends(backends []gatewayv1alpha1.Backend) []*networkBackend {
	var compiled []*networkBackend
	for i := range backends {
		compiled = append(compiled, compileNetworkBackend(&backends[i]))
	}

	return compiled
}

func backendResource(name string) gatewayv1alpha1.Backend {
	return gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: gatewayv1alpha1.BackendSpec{Endpoints: []gatewayv1alpha1.Endpoint{
			{Address: "127.0.0.1", Port: 8081, Weight: 1},
		}},
	}
}
