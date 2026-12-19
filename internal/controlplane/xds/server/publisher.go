package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	sharedEnvoyNodePrefix = "ingate-envoy"
	instanceGroupMetaKey  = "instance_group"
)

// Publisher 管理 Envoy Delta ADS 与 AI/Edge 物理分离缓存，均按 instance_group 完全隔离，
// 并维护按实例组独立的 Last-Known-Good 快照回滚能力。
type Publisher struct {
	opts       compiler.Options
	envoyCache cachev3.SnapshotCache
	muxCache   cachev3.Cache

	mu            sync.Mutex
	linearCaches  map[string]*groupLinearCaches
	groups        map[string]*groupSnapshotState
	initialized   atomic.Bool
	latestVersion atomic.Int64
}

type instanceGroupNodeHash struct{}

type groupLinearCaches struct {
	ai       *cachev3.LinearCache
	edge     *cachev3.LinearCache
	aiKeys   map[string]struct{}
	edgeKeys map[string]struct{}
}

type groupSnapshotState struct {
	lkg     *compiler.CompiledSnapshot
	current *compiler.CompiledSnapshot
}

type groupMuxCache struct {
	pub *Publisher
}

// NewPublisher 构造 xDS 快照发布器。
func NewPublisher(opts compiler.Options) *Publisher {
	opts = compiler.NormalizeOptions(opts)
	p := &Publisher{
		opts:         opts,
		envoyCache:   cachev3.NewSnapshotCache(false, instanceGroupNodeHash{}, nil),
		linearCaches: make(map[string]*groupLinearCaches),
		groups:       make(map[string]*groupSnapshotState),
	}
	p.muxCache = &groupMuxCache{pub: p}
	p.ensureGroupLinearCaches(gateway.DefaultInstanceGroup)

	return p
}

// Cache 返回供 Delta ADS 服务器使用的按 instance_group 分区聚合缓存。
func (p *Publisher) Cache() cachev3.Cache {
	return p.muxCache
}

// CompileOptions 返回当前编译器选项，便于业务层调用写前 DryRun。
func (p *Publisher) CompileOptions() compiler.Options {
	return p.opts
}

// LatestRevision 返回最近一次成功安装到默认实例组缓存的配置修订号。
func (p *Publisher) LatestRevision() int64 {
	return p.latestVersion.Load()
}

// CheckReady 检查是否已至少完成一次有效快照安装（合法空配置也视为就绪）。
func (p *Publisher) CheckReady() error {
	if !p.initialized.Load() {
		return errors.New("xDS snapshot cache is not initialized")
	}

	return nil
}

// Publish 编译并原子安装一份新配置快照至其目标 instance_group（默认 default）。
// 若编译失败则返回错误并保留该实例组上一份 LKG 快照。
func (p *Publisher) Publish(ctx context.Context, snapshot resource.Snapshot) (compiler.CompileReport, error) {
	return p.PublishForGroup(ctx, snapshot.InstanceGroup, snapshot)
}

// PublishForGroup 编译并将 Envoy/AI/Edge 快照全部独立安装到指定灰度实例组，不影响同集群其他实例组。
func (p *Publisher) PublishForGroup(ctx context.Context, group string, snapshot resource.Snapshot) (compiler.CompileReport, error) {
	snapshot.InstanceGroup = gateway.NormalizeInstanceGroup(group)
	compiled, err := compiler.Compile(snapshot, p.opts)
	if err != nil {
		return compiler.CompileReport{Revision: snapshot.Revision}, err
	}

	if err := p.install(ctx, snapshot.InstanceGroup, compiled, true); err != nil {
		return compiler.CompileReport{
			Revision:         compiled.Revision,
			ResourceStatuses: compiled.Statuses,
		}, err
	}

	return compiler.CompileReport{
		Revision:         compiled.Revision,
		ResourceStatuses: compiled.Statuses,
	}, nil
}

// MarkCurrentAsLKG 在收到默认实例组数据面节点成功 ACK 后，将当前版本提升为已验证 LKG。
func (p *Publisher) MarkCurrentAsLKG(revision int64) {
	p.MarkGroupAsLKG(gateway.DefaultInstanceGroup, revision)
}

// MarkGroupAsLKG 将指定实例组当前版本提升为已验证 LKG。
func (p *Publisher) MarkGroupAsLKG(group string, revision int64) {
	group = gateway.NormalizeInstanceGroup(group)

	p.mu.Lock()
	defer p.mu.Unlock()

	if st := p.groups[group]; st != nil && st.current != nil && st.current.Revision == revision {
		st.lkg = st.current
	}
}

// RollbackToLKG 将默认实例组快照回切至上一份已验证的 Last-Known-Good 快照。
func (p *Publisher) RollbackToLKG(ctx context.Context) error {
	return p.RollbackGroupToLKG(ctx, gateway.DefaultInstanceGroup)
}

// RollbackGroupToLKG 将指定实例组快照回切至其独立的 Last-Known-Good 快照。
func (p *Publisher) RollbackGroupToLKG(ctx context.Context, group string) error {
	group = gateway.NormalizeInstanceGroup(group)

	p.mu.Lock()
	var target *compiler.CompiledSnapshot
	if st := p.groups[group]; st != nil {
		target = st.lkg
	}

	p.mu.Unlock()

	if target == nil {
		return errors.New("no last-known-good snapshot available for rollback")
	}

	return p.install(ctx, group, target, false)
}

// GroupRevision 返回指定灰度实例组当前生效的快照版本号。
func (p *Publisher) GroupRevision(group string) int64 {
	group = gateway.NormalizeInstanceGroup(group)

	p.mu.Lock()
	defer p.mu.Unlock()

	if st := p.groups[group]; st != nil && st.current != nil {
		return st.current.Revision
	}

	return 0
}

// ID 按 Envoy 节点元数据中的 instance_group 隔离快照键，支持同集群多实例组独立灰度发布。
func (instanceGroupNodeHash) ID(node *corev3.Node) string {
	return envoyNodeKey(extractInstanceGroup(node))
}

func (m *groupMuxCache) CreateWatch(req *cachev3.Request, state cachev3.Subscription, out chan cachev3.Response) (func(), error) {
	return m.routeCache(req.TypeUrl, req.Node).CreateWatch(req, state, out)
}

func (m *groupMuxCache) CreateDeltaWatch(req *cachev3.DeltaRequest, state cachev3.Subscription, out chan cachev3.DeltaResponse) (func(), error) {
	return m.routeCache(req.TypeUrl, req.Node).CreateDeltaWatch(req, state, out)
}

func (m *groupMuxCache) Fetch(ctx context.Context, req *cachev3.Request) (cachev3.Response, error) {
	return m.routeCache(req.TypeUrl, req.Node).Fetch(ctx, req)
}

func (m *groupMuxCache) routeCache(typeURL string, node *corev3.Node) cachev3.Cache {
	switch typeURL {
	case gateway.AIResourceType:
		return m.pub.ensureGroupLinearCaches(extractInstanceGroup(node)).ai
	case gateway.EdgeResourceType:
		return m.pub.ensureGroupLinearCaches(extractInstanceGroup(node)).edge
	default:
		return m.pub.envoyCache
	}
}

func (p *Publisher) ensureGroupLinearCaches(group string) *groupLinearCaches {
	group = gateway.NormalizeInstanceGroup(group)

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.ensureGroupLinearCachesLocked(group)
}

func (p *Publisher) ensureGroupLinearCachesLocked(group string) *groupLinearCaches {
	if gc, ok := p.linearCaches[group]; ok {
		return gc
	}

	gc := &groupLinearCaches{
		ai:       cachev3.NewLinearCache(gateway.AIResourceType),
		edge:     cachev3.NewLinearCache(gateway.EdgeResourceType),
		aiKeys:   make(map[string]struct{}),
		edgeKeys: make(map[string]struct{}),
	}
	p.linearCaches[group] = gc

	return gc
}

func (p *Publisher) install(ctx context.Context, group string, compiled *compiler.CompiledSnapshot, updateCurrent bool) error {
	group = gateway.NormalizeInstanceGroup(group)

	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.envoyCache.SetSnapshot(ctx, envoyNodeKey(group), compiled.Envoy); err != nil {
		return fmt.Errorf("install Envoy snapshot for group %q: %w", group, err)
	}

	gc := p.ensureGroupLinearCachesLocked(group)
	if err := replaceLinearCache(gc.ai, gc.aiKeys, compiled.AIResources); err != nil {
		return fmt.Errorf("install AI snapshot for group %q: %w", group, err)
	}

	if err := replaceLinearCache(gc.edge, gc.edgeKeys, compiled.EdgeResources); err != nil {
		return fmt.Errorf("install Edge snapshot for group %q: %w", group, err)
	}

	st := p.groups[group]
	if st == nil {
		st = &groupSnapshotState{}
		p.groups[group] = st
	}

	if updateCurrent {
		if st.lkg == nil {
			st.lkg = compiled
		} else if st.current != nil && st.current.Revision != compiled.Revision {
			st.lkg = st.current
		}

		st.current = compiled
	} else {
		st.current = compiled
	}

	if group == gateway.DefaultInstanceGroup {
		p.latestVersion.Store(compiled.Revision)
	}

	p.initialized.Store(true)

	return nil
}

func extractInstanceGroup(node *corev3.Node) string {
	if node != nil && node.GetMetadata() != nil {
		if field, ok := node.GetMetadata().GetFields()[instanceGroupMetaKey]; ok {
			if val := field.GetStringValue(); val != "" {
				return gateway.NormalizeInstanceGroup(val)
			}
		}
	}

	return gateway.DefaultInstanceGroup
}

func envoyNodeKey(group string) string {
	return sharedEnvoyNodePrefix + "/" + gateway.NormalizeInstanceGroup(group)
}

func replaceLinearCache(cache *cachev3.LinearCache, tracked map[string]struct{}, next map[string]cachetypes.Resource) error {
	var removals []string
	for existing := range tracked {
		if _, ok := next[existing]; !ok {
			removals = append(removals, existing)
		}
	}

	updates := make(map[string]cachetypes.Resource, len(next))
	maps.Copy(updates, next)

	if err := cache.UpdateResources(updates, removals); err != nil {
		return err
	}

	clear(tracked)
	for k := range next {
		tracked[k] = struct{}{}
	}

	return nil
}
