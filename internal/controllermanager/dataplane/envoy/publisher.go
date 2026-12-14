package envoy

import (
	"context"
	"fmt"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

const sharedDataPlaneCluster = aidataplanev1.SharedDataPlaneCluster

// Publisher 编译变更的 Envoy IR 并将完整视图安装到原生 SnapshotCache。
type Publisher struct {
	cache             cachev3.SnapshotCache
	resources         dataplane.IRMap[resourceKey, resourceIR]
	aiEgressSocket    string
	aiIngressSocket   string
	accessLogSocket   string
	policyRLSSocket   string
	systemCABundle    string
	rlsConnect        time.Duration
	rlsOpen           time.Duration
	rlsClosed         time.Duration
	retryNotification bool
}

type clusterHash struct{}

// PublisherOption 配置发布器的启动期选项。
type PublisherOption func(*Publisher)

// NewPublisher 创建按 Envoy node.cluster 分组的 ADS Snapshot Cache。
func NewPublisher(aiIngressSocket, aiEgressSocket string, options ...PublisherOption) *Publisher {
	p := &Publisher{
		cache:           cachev3.NewSnapshotCache(true, clusterHash{}, nil),
		aiEgressSocket:  aiEgressSocket,
		aiIngressSocket: aiIngressSocket,
		systemCABundle:  defaultSystemCABundle,
		rlsConnect:      time.Second,
		rlsOpen:         50 * time.Millisecond,
		rlsClosed:       100 * time.Millisecond,
	}
	for _, option := range options {
		option(p)
	}

	return p
}

// WithAccessLogSocket 为公网监听器启用本地 Envoy ALS。
func WithAccessLogSocket(socket string) PublisherOption {
	return func(p *Publisher) { p.accessLogSocket = socket }
}

// WithPolicyRLSSocket 为公网 HTTPRoute 配置本地限流服务。
func WithPolicyRLSSocket(socket string) PublisherOption {
	return func(p *Publisher) { p.policyRLSSocket = socket }
}

// WithSystemCABundle 指定 Envoy 所在环境中的系统 CA 文件。
func WithSystemCABundle(filename string) PublisherOption {
	return func(p *Publisher) {
		if filename != "" {
			p.systemCABundle = filename
		}
	}
}

// WithPolicyRLSTimeouts 配置连接和两种故障策略的调用超时，零值沿用默认。
func WithPolicyRLSTimeouts(connect, failOpen, failClosed time.Duration) PublisherOption {
	return func(p *Publisher) {
		if connect > 0 {
			p.rlsConnect = connect
		}

		if failOpen > 0 {
			p.rlsOpen = failOpen
		}

		if failClosed > 0 {
			p.rlsClosed = failClosed
		}
	}
}

// PublishTopology 同批安装 HTTP 和 AI 的 Envoy IR。构建失败时尝试各自恢复可用输出。
func (p *Publisher) PublishTopology(ctx context.Context, http dataplane.Config, ai aidataplane.Config) (error, error) {
	applied, err := p.apply(ctx, true, func(desired map[resourceKey]resourceIR) error {
		p.setHTTP(desired, http)

		return p.setAI(desired, ai)
	})
	if err == nil {
		return nil, nil
	}

	if applied {
		return err, err
	}

	return p.Publish(ctx, http), p.PublishAI(ctx, ai)
}

// Publish 替换 HTTP IR，保留 AI 配置的入口和出口。
func (p *Publisher) Publish(ctx context.Context, config dataplane.Config) error {
	_, err := p.apply(ctx, true, func(desired map[resourceKey]resourceIR) error {
		p.setHTTP(desired, config)

		return nil
	})

	return err
}

// PublishAI 替换 AI 入口和出口 IR，保留普通 HTTP 配置。
func (p *Publisher) PublishAI(ctx context.Context, config aidataplane.Config) error {
	_, err := p.apply(ctx, true, func(desired map[resourceKey]resourceIR) error {
		return p.setAI(desired, config)
	})

	return err
}

// PublishBackend 仅替换已引用 Backend 的 Cluster IR。首次拓扑尚未发布前不安装空快照。
func (p *Publisher) PublishBackend(ctx context.Context, backend dataplane.Backend) error {
	_, err := p.apply(ctx, false, func(desired map[resourceKey]resourceIR) error {
		key := resourceKey{kind: backendCluster, name: backend.Name}
		current := desired[key].backend
		if current != nil {
			next := *current
			next.backend = ownBackend(backend)
			desired[key] = resourceIR{backend: &next}
		}

		return nil
	})

	return err
}

// DiscoveryCache 只提供原生发现接口。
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

func (p *Publisher) apply(
	ctx context.Context,
	initialize bool,
	edit func(map[resourceKey]resourceIR) error,
) (bool, error) {
	var applied bool
	err := p.resources.Apply(edit, func(changes []dataplane.IRUpdate[resourceKey, resourceIR]) (bool, error) {
		current, _ := p.cache.GetSnapshot(sharedDataPlaneCluster)
		if current == nil && !initialize {
			return false, nil
		}

		if len(changes) == 0 && current != nil && !p.retryNotification {
			return true, nil
		}

		next := current
		if len(changes) != 0 || current == nil {
			snapshot, err := p.compileSnapshot(current, changes)
			if err != nil {
				return false, err
			}

			next = snapshot
		}

		// SetSnapshot 先安装再通知。通知失败仍保留已安装的 IR 和 protobuf。
		err := p.cache.SetSnapshot(ctx, sharedDataPlaneCluster, next)
		applied = true
		p.retryNotification = err != nil
		if err != nil {
			return true, fmt.Errorf("publish xDS snapshot: %w", err)
		}

		return true, nil
	})

	return applied, err
}

// ID 使用 node.cluster，让同一数据面组的所有 Envoy 副本取得相同配置。
func (clusterHash) ID(node *corev3.Node) string {
	return node.GetCluster()
}
