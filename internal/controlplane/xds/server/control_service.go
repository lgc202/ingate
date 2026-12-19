package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/gateway"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

const (
	defaultScaleDownDebounce = 30 * time.Second
	defaultStatusFlushPeriod = 15 * time.Second
	defaultNodeTTL           = 45 * time.Second
)

// NodeHeartbeat 描述数据面节点经双向心跳上报的收敛与降级态。
type NodeHeartbeat struct {
	Cluster           string
	NodeID            string
	Role              string
	AppliedRevision   int64
	Acked             bool
	NACKReason        string
	RateLimitDegraded bool
	LastSeen          time.Time
}

// NodeStatusFlusher 将内存中聚合并节流的节点状态批量刷新到运行态存储（由组合根注入，避免 xds 依赖 opsstore）。
type NodeStatusFlusher func(ctx context.Context, nodes []NodeHeartbeat) error

// ControlServiceOptions 配置控制面心跳聚合与节流落库参数。
type ControlServiceOptions struct {
	Publisher         *Publisher
	Security          *Security
	Flusher           NodeStatusFlusher
	ScaleDownDebounce time.Duration
	StatusFlushPeriod time.Duration
	NodeTTL           time.Duration
	Now               func() time.Time
	Logger            *slog.Logger
}

// ControlService 实现 control.v1.ControlService 的双向心跳聚合。
// 维护防抖后的在线 edge 节点数 N（用于 limit/N 降级），并定期批量刷盘节点 ACK/NACK 状态。
type ControlService struct {
	controlv1.UnimplementedControlServiceServer

	publisher         *Publisher
	security          *Security
	flusher           NodeStatusFlusher
	scaleDownDebounce time.Duration
	statusFlushPeriod time.Duration
	nodeTTL           time.Duration
	now               func() time.Time
	logger            *slog.Logger

	mu                sync.Mutex
	nodes             map[string]NodeHeartbeat
	dirty             bool
	publishedEdgeN    int32
	pendingLowerSince time.Time
}

// NewControlService 构造控制面心跳与节点状态聚合服务。
func NewControlService(opts ControlServiceOptions) *ControlService {
	debounce := opts.ScaleDownDebounce
	if debounce <= 0 {
		debounce = defaultScaleDownDebounce
	}

	flushPeriod := opts.StatusFlushPeriod
	if flushPeriod <= 0 {
		flushPeriod = defaultStatusFlushPeriod
	}

	nodeTTL := opts.NodeTTL
	if nodeTTL <= 0 {
		nodeTTL = defaultNodeTTL
	}

	now := opts.Now
	if now == nil {
		now = time.Now
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &ControlService{
		publisher:         opts.Publisher,
		security:          opts.Security,
		flusher:           opts.Flusher,
		scaleDownDebounce: debounce,
		statusFlushPeriod: flushPeriod,
		nodeTTL:           nodeTTL,
		now:               now,
		logger:            logger,
		nodes:             make(map[string]NodeHeartbeat),
		publishedEdgeN:    1,
	}
}

// Run 周期清理过期节点并将内存中的节点收敛态节流批量刷新到存储，实现 serve.Runner。
func (s *ControlService) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.statusFlushPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			s.flushOnce(flushCtx)
			cancel()

			return nil
		case <-ticker.C:
			s.flushOnce(ctx)
		}
	}
}

// Heartbeat 接收数据面周期心跳并实时回推防抖后的在线 edge 节点数 N 与最新配置版本。
func (s *ControlService) Heartbeat(stream controlv1.ControlService_HeartbeatServer) error {
	if s.security != nil {
		roles, err := s.security.authenticate(stream.Context())
		if err != nil {
			return err
		}

		if !roles[RoleEdge] && !roles[RoleAI] && !roles[RoleDataplane] {
			return status.Error(codes.PermissionDenied, "client role not permitted for heartbeat")
		}
	}

	var trackedKey string
	defer func() {
		if trackedKey != "" {
			s.removeNode(trackedKey)
		}
	}()

	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		if req.GetNodeId() == "" {
			return status.Error(codes.InvalidArgument, "node_id is required")
		}

		cluster := gateway.NormalizeCluster(req.GetCluster())
		trackedKey = cluster + "/" + req.GetNodeId()
		edgeN := s.recordHeartbeat(trackedKey, NodeHeartbeat{
			Cluster:           cluster,
			NodeID:            req.GetNodeId(),
			Role:              req.GetRole(),
			AppliedRevision:   req.GetAppliedRevision(),
			Acked:             req.GetAcked(),
			NACKReason:        req.GetNackReason(),
			RateLimitDegraded: req.GetRatelimitDegraded(),
			LastSeen:          s.now().UTC(),
		})

		if s.publisher != nil && req.GetAcked() {
			s.publisher.MarkCurrentAsLKG(req.GetAppliedRevision())
		}

		var latestRev int64
		if s.publisher != nil {
			latestRev = s.publisher.LatestRevision()
		}

		if err := stream.Send(&controlv1.HeartbeatResponse{
			ActiveEdgeCount: edgeN,
			LatestRevision:  latestRev,
			ServerTime:      timestamppb.New(s.now().UTC()),
		}); err != nil {
			return err
		}
	}
}

// ActiveEdgeCount 返回当前防抖后的在线 edge 节点数（保证至少为 1）。
func (s *ControlService) ActiveEdgeCount() int32 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.computeEdgeCountLocked(s.now().UTC())
}

// SnapshotNodes 返回当前内存中追踪的活跃节点状态快照。
func (s *ControlService) SnapshotNodes() []NodeHeartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]NodeHeartbeat, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, n)
	}

	return out
}

func (s *ControlService) recordHeartbeat(key string, hb NodeHeartbeat) int32 {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nodes[key] = hb
	s.dirty = true

	return s.computeEdgeCountLocked(hb.LastSeen)
}

func (s *ControlService) removeNode(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.nodes[key]; ok {
		delete(s.nodes, key)
		s.dirty = true
	}

	s.computeEdgeCountLocked(s.now().UTC())
}

// computeEdgeCountLocked 扩容立即生效，缩容经防抖窗口（默认 30s）后才下调，且永不低于 1。
func (s *ControlService) computeEdgeCountLocked(now time.Time) int32 {
	var raw int32
	for key, node := range s.nodes {
		if now.Sub(node.LastSeen) > s.nodeTTL {
			delete(s.nodes, key)
			s.dirty = true
			continue
		}

		if node.Role == "edge" || node.Role == "all" || node.Role == RoleDataplane {
			raw++
		}
	}

	if raw < 1 {
		raw = 1
	}

	if raw >= s.publishedEdgeN {
		s.publishedEdgeN = raw
		s.pendingLowerSince = time.Time{}

		return s.publishedEdgeN
	}

	if s.pendingLowerSince.IsZero() {
		s.pendingLowerSince = now
		return s.publishedEdgeN
	}

	if now.Sub(s.pendingLowerSince) >= s.scaleDownDebounce {
		s.publishedEdgeN = raw
		s.pendingLowerSince = time.Time{}
	}

	return s.publishedEdgeN
}

func (s *ControlService) flushOnce(ctx context.Context) {
	s.mu.Lock()
	s.computeEdgeCountLocked(s.now().UTC())
	if !s.dirty || s.flusher == nil {
		s.mu.Unlock()
		return
	}

	batch := make([]NodeHeartbeat, 0, len(s.nodes))
	for _, node := range s.nodes {
		batch = append(batch, node)
	}

	s.dirty = false
	s.mu.Unlock()

	if len(batch) == 0 {
		return
	}

	if err := s.flusher(ctx, batch); err != nil {
		s.logger.WarnContext(ctx, "flush node heartbeat statuses failed", "count", len(batch), "error", err)
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
	}
}
