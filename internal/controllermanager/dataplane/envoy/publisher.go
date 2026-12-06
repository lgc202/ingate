package envoy

import (
	"context"
	"fmt"
	"slices"
	"sync"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const sharedDataPlaneCluster = aidataplanev1.SharedDataPlaneCluster

// Publisher 保存共享 Envoy 数据面的完整 xDS 配置。
type Publisher struct {
	cache           cachev3.SnapshotCache
	aiEgressSocket  string
	aiIngressSocket string
	// mu 串行化 HTTP/AI 增量转换、两类期望配置的合并与发布，保存最近构建有效的只读结果。
	// SetSnapshot 的 Watch 通知错误不代表缓存未更新，不能据此回滚该状态。
	mu      sync.Mutex
	http    httpTranslation
	ai      aiTranslation
	ingress ingressTranslation
}

type clusterHash struct{}

// PublisherOption 配置发布器的启动期选项。
type PublisherOption func(*Publisher)

// WithAccessLogSocket 为公网监听器启用本地 Envoy ALS。
func WithAccessLogSocket(socket string) PublisherOption {
	return func(p *Publisher) {
		p.http.accessLogSocket = socket
		p.ai.accessLogEnabled = socket != ""
	}
}

// NewPublisher 创建按 Envoy node.cluster 分组的 ADS Snapshot Cache。
func NewPublisher(aiIngressSocket, aiEgressSocket string, options ...PublisherOption) *Publisher {
	p := &Publisher{
		cache:           cachev3.NewSnapshotCache(true, clusterHash{}, nil),
		aiEgressSocket:  aiEgressSocket,
		aiIngressSocket: aiIngressSocket,
	}
	for _, option := range options {
		option(p)
	}

	return p
}

// Publish 替换 HTTP 期望配置，并与最近构建有效的 AI 入口/出口合并为完整 xDS 视图。
// 返回成功表示 Cache 已更新，不表示 Envoy 已 ACK 或开始接流量。
func (p *Publisher) Publish(ctx context.Context, config dataplane.Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	translation, err := p.http.compile(config)
	if err != nil {
		return fmt.Errorf("build xDS resources: %w", err)
	}

	return p.publish(ctx, translation, p.ai)
}

// PublishAI 替换模型入口和出口，保留最近成功的 HTTP 配置；合法空配置撤销 AI 资源。
// 构建失败保留已有结果；缓存安装后的通知错误保留新期望，交给协调器重试。
// 与 Publish 可并发调用，不保存调用方的可变集合，不回滚可能已经发出的 xDS。
func (p *Publisher) PublishAI(ctx context.Context, config aidataplane.Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	translation, err := p.ai.compile(config, p.aiIngressSocket, p.aiEgressSocket)
	if err != nil {
		return fmt.Errorf("build AI xDS resources: %w", err)
	}

	return p.publish(ctx, p.http, translation)
}

// DiscoveryCache 只提供原生发现接口；快照写入仍由 Publisher 串行管理。
func (p *Publisher) DiscoveryCache() cachev3.Cache {
	return p.cache
}

// CheckReady 要求至少安装过一份有效的 Envoy 快照，合法空配置也满足条件。
func (p *Publisher) CheckReady() error {
	if _, err := p.cache.GetSnapshot(sharedDataPlaneCluster); err != nil {
		return fmt.Errorf("initial Envoy configuration is unavailable: %w", err)
	}

	return nil
}

func (p *Publisher) publish(ctx context.Context, http httpTranslation, ai aiTranslation) error {
	httpResources := http.resources
	aiResources := ai.resources
	ingress := p.ingress.merge(httpResources.routes, aiResources.ingressRoutes)
	resources := resourceSet{
		listeners: append(slices.Clone(httpResources.listeners), aiResources.listeners...),
		routes:    append(slices.Clone(ingress.routes), aiResources.routes...),
		clusters:  append(slices.Clone(httpResources.clusters), aiResources.clusters...),
		endpoints: append(slices.Clone(httpResources.endpoints), aiResources.endpoints...),
		secrets:   httpResources.secrets,
	}
	snapshot, err := newSnapshot(resources)
	if err != nil {
		return fmt.Errorf("build xDS snapshot: %w", err)
	}

	var desired cachev3.ResourceSnapshot = snapshot
	current, err := p.cache.GetSnapshot(sharedDataPlaneCluster)
	if err == nil {
		if sameVersions(current, snapshot) {
			desired = current
		} else {
			reuseSnapshotResources(current, snapshot)
		}
	}

	// 原生 Cache 先安装再通知，通知可因取消失败且部分 Watch 已收到结果。
	// 记录同一份期望；即使版本未变也再次调用，以恢复上次失败后仍悬挂的 Watch。
	p.http = http
	p.ingress = ingress
	p.ai = ai
	if err := p.cache.SetSnapshot(ctx, sharedDataPlaneCluster, desired); err != nil {
		return fmt.Errorf("publish xDS snapshot: %w", err)
	}

	return nil
}

// ID 使用 node.cluster，让同一数据面组的所有 Envoy 副本取得相同配置。
func (clusterHash) ID(node *corev3.Node) string {
	return node.GetCluster()
}
