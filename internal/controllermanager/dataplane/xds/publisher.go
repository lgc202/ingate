// Package xds 组合 Envoy 与 AI Proxy 配置缓存，提供共享数据面组的 Delta ADS 分发。
package xds

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/envoy"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const sharedDataPlaneCluster = aidataplanev1.SharedDataPlaneCluster

// Publisher 将同一次 AI 编译的两类输出分别安装到原生 SnapshotCache 和 AI Proxy LinearCache。
// 缓存安装不是跨代理事务，也不表示客户端已经 ACK 或后端已可用。
type Publisher struct {
	// security 同时决定 Server 的传输认证与凭据发布权限，启动后保持只读。
	security *Security
	// mu 保证并发拓扑发布在两个缓存中采用同一安装顺序。
	mu          sync.Mutex
	envoy       *envoy.Publisher
	aiResources *aiResourceCache
	cache       *cachev3.MuxCache
}

// NewPublisher 创建两类内存缓存，不监听网络或启动后台任务。
func NewPublisher(aiIngressSocket, aiEgressSocket string, security *Security, options ...envoy.PublisherOption) *Publisher {
	p := &Publisher{
		security:    security,
		envoy:       envoy.NewPublisher(aiIngressSocket, aiEgressSocket, options...),
		aiResources: newAIResourceCache(),
	}
	p.cache = &cachev3.MuxCache{
		Classify: func(request *cachev3.Request) string {
			return p.classify(request.GetTypeUrl(), request.GetNode().GetCluster())
		},
		ClassifyDelta: func(request *cachev3.DeltaRequest) string {
			return p.classify(request.GetTypeUrl(), request.GetNode().GetCluster())
		},
		Caches: map[string]cachev3.Cache{
			"envoy":   p.envoy.DiscoveryCache(),
			"aiproxy": p.aiResources.cache,
		},
	}

	return p
}

// PublishTopology 同批更新 Envoy 拓扑，并独立发布 AI Proxy 拓扑资源。
func (p *Publisher) PublishTopology(
	ctx context.Context,
	http dataplane.Config,
	ai *aidataplane.Config,
	resources map[string]dataplane.AIResource,
) (error, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	http = p.publicHTTP(http)
	if ai == nil {
		return p.envoy.Publish(ctx, http), nil
	}

	httpErr, envoyAIErr := p.envoy.PublishTopology(ctx, http, *ai)
	aiErr := p.publishAIResources(ctx, resources)

	return httpErr, errors.Join(envoyAIErr, aiErr)
}

// Publish 更新普通 HTTP 输出，不改动 AI Proxy 资源。
func (p *Publisher) Publish(ctx context.Context, config dataplane.Config) error {
	return p.envoy.Publish(ctx, p.publicHTTP(config))
}

// PublishAI 独立尝试两个缓存的安装；失败交给协调器对最新期望重试，不回滚已发出的结果。
// resources 必须来自同一次编译的 config；调用期间不能修改，返回后可以复用调用方存储。
func (p *Publisher) PublishAI(
	ctx context.Context,
	config aidataplane.Config,
	resources []*aidataplanev1.Resource,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.security == nil {
		// 开发通道保留规则的认证引用，缺少凭据时由 AI Proxy 拒绝依赖请求。
		// 只筛除独立凭据，不能沿用旧的匿名规则或向明文连接发布密钥。
		var public []*aidataplanev1.Resource
		for _, resource := range resources {
			if resource.GetAuthentication() == nil {
				public = append(public, resource)
			}
		}

		resources = public
	}

	envoyErr := p.envoy.PublishAI(ctx, config)
	if envoyErr != nil {
		envoyErr = fmt.Errorf("publish Envoy AI resources: %w", envoyErr)
	}

	aiErr := p.aiResources.publish(ctx, resources)
	if aiErr != nil {
		aiErr = fmt.Errorf("publish AI Proxy resources: %w", aiErr)
	}

	return errors.Join(envoyErr, aiErr)
}

// PublishAIIR 更新 AI 拓扑，不读取 Consumer 或 ConsumerKey。
func (p *Publisher) PublishAIIR(
	ctx context.Context,
	config aidataplane.Config,
	resources map[string]dataplane.AIResource,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	envoyErr := p.envoy.PublishAI(ctx, config)
	if envoyErr != nil {
		envoyErr = fmt.Errorf("publish Envoy AI resources: %w", envoyErr)
	}

	return errors.Join(envoyErr, p.publishAIResources(ctx, resources))
}

// PublishConsumerKeys 更新独立的调用方密钥集合。
func (p *Publisher) PublishConsumerKeys(ctx context.Context, resources map[string]dataplane.AIResource) error {
	return p.aiResources.apply(ctx, resources, consumerKeyResource, false)
}

// PublishBackend 仅更新 Envoy 后端 Cluster IR。
func (p *Publisher) PublishBackend(ctx context.Context, backend dataplane.Backend) error {
	return p.envoy.PublishBackend(ctx, backend)
}

// SupportsHTTPS 表示 Envoy 可以通过已认证的 ADS 通道获取入口证书。
func (p *Publisher) SupportsHTTPS() bool {
	return p.security != nil
}

func (p *Publisher) publicHTTP(config dataplane.Config) dataplane.Config {
	if p.SupportsHTTPS() {
		return config
	}

	var listeners []dataplane.Listener
	for _, listener := range config.Listeners {
		if !slices.ContainsFunc(listener.Hosts, func(host dataplane.Host) bool { return host.TLS != nil }) {
			listeners = append(listeners, listener)
		}
	}

	config.Listeners = listeners

	return config
}

func (p *Publisher) publishAIResources(ctx context.Context, resources map[string]dataplane.AIResource) error {
	if p.security == nil {
		public := make(map[string]dataplane.AIResource, len(resources))
		for name, resource := range resources {
			if !strings.HasPrefix(name, "authentication/") {
				public[name] = resource
			}
		}

		resources = public
	}

	if err := p.aiResources.apply(ctx, resources, func(name string) bool { return !consumerKeyResource(name) }, true); err != nil {
		return fmt.Errorf("publish AI Proxy resources: %w", err)
	}

	return nil
}

func (p *Publisher) checkReady() error {
	if err := p.envoy.CheckReady(); err != nil {
		return err
	}

	if !p.aiResources.initialized.Load() {
		return errors.New("initial AI Proxy configuration is unavailable")
	}

	return nil
}

// classify 按类型分流而非读取客户端自报的代理角色；这不是服务间鉴权。
// AI Proxy 首次编译前拒绝订阅，避免将未初始化的空缓存解释为有效空配置。
func (p *Publisher) classify(typeURL, cluster string) string {
	if cluster != sharedDataPlaneCluster || !supportedResourceType(typeURL) {
		return ""
	}

	if typeURL == resourcev3.SecretType && p.security == nil {
		return ""
	}

	if typeURL == aidataplanev1.ResourceType {
		if !p.aiResources.initialized.Load() {
			return ""
		}

		return "aiproxy"
	}

	return "envoy"
}
