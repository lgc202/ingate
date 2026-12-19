// Package edge 装配数据面边缘角色的同步热路径（edge-sync.sock）、异步日志面（edge-als.sock）、控制心跳与私网探测服务。
package edge

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/gateway"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

const defaultHeartbeatInterval = 15 * time.Second

// HeartbeatOptions 配置边缘节点向控制面发送周期心跳及维护 LKG 在线节点数 N 的参数。
type HeartbeatOptions struct {
	Client            controlv1.ControlServiceClient
	Cluster           string
	NodeID            string
	Role              string
	MinNodes          int
	Interval          time.Duration
	AppliedRevisionFn func() int64
	LastNACKFn        func() string
	DegradedFn        func() bool
	Logger            *slog.Logger
}

// HeartbeatRunner 实现 serve.Runner，向控制面上报节点收敛与降级态并维护 LKG active_edge_count。
// 控制面失联时绝不将 N 归零或重置为 1，始终保持 Last-Known-Good 值且不低于 minNodes。
type HeartbeatRunner struct {
	client            controlv1.ControlServiceClient
	cluster           string
	nodeID            string
	role              string
	minNodes          int32
	interval          time.Duration
	appliedRevisionFn func() int64
	lastNACKFn        func() string
	degradedFn        func() bool
	logger            *slog.Logger

	activeEdgeN atomic.Int32
}

// NewHeartbeatRunner 构造边缘控制心跳运行器。
func NewHeartbeatRunner(opts HeartbeatOptions) *HeartbeatRunner {
	minNodes := int32(max(opts.MinNodes, 1))
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	r := &HeartbeatRunner{
		client:            opts.Client,
		cluster:           gateway.NormalizeCluster(opts.Cluster),
		nodeID:            opts.NodeID,
		role:              opts.Role,
		minNodes:          minNodes,
		interval:          interval,
		appliedRevisionFn: opts.AppliedRevisionFn,
		lastNACKFn:        opts.LastNACKFn,
		degradedFn:        opts.DegradedFn,
		logger:            logger,
	}
	r.activeEdgeN.Store(minNodes)

	return r
}

// ActiveEdgeCount 返回当前受保护的 LKG 在线 edge 节点数（始终 >= minNodes），供限流降级 limit/N 使用。
func (r *HeartbeatRunner) ActiveEdgeCount() int {
	return int(max(r.activeEdgeN.Load(), r.minNodes))
}

// Run 维持到控制面的双向心跳流并在断流时自动退避重连，同时保持 LKG 节点数不归零。
func (r *HeartbeatRunner) Run(ctx context.Context) error {
	if r.client == nil {
		<-ctx.Done()
		return nil
	}

	retry := backoff.NewExponentialBackOff()
	retry.InitialInterval = time.Second
	retry.MaxInterval = 30 * time.Second

	for ctx.Err() == nil {
		if err := r.runStream(ctx); err != nil && ctx.Err() == nil {
			r.logger.WarnContext(ctx, "control plane heartbeat interrupted; keeping LKG active_edge_count",
				"active_edge_count", r.ActiveEdgeCount(), "error", err)
		}

		if ctx.Err() != nil {
			return nil
		}

		timer := time.NewTimer(retry.NextBackOff())
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}

	return nil
}

func (r *HeartbeatRunner) runStream(ctx context.Context) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := r.client.Heartbeat(streamCtx)
	if err != nil {
		return err
	}

	if err := r.sendOnce(stream); err != nil {
		return err
	}

	recvDone := make(chan error, 1)
	go func() {
		for {
			resp, recvErr := stream.Recv()
			if recvErr != nil {
				recvDone <- recvErr
				return
			}

			if n := resp.GetActiveEdgeCount(); n >= r.minNodes {
				r.activeEdgeN.Store(n)
			}
		}
	}()

	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = stream.CloseSend()
			return nil
		case err := <-recvDone:
			return err
		case <-ticker.C:
			if err := r.sendOnce(stream); err != nil {
				return err
			}
		}
	}
}

func (r *HeartbeatRunner) sendOnce(stream controlv1.ControlService_HeartbeatClient) error {
	var rev int64
	if r.appliedRevisionFn != nil {
		rev = r.appliedRevisionFn()
	}

	var nack string
	if r.lastNACKFn != nil {
		nack = r.lastNACKFn()
	}

	var degraded bool
	if r.degradedFn != nil {
		degraded = r.degradedFn()
	}

	return stream.Send(&controlv1.HeartbeatRequest{
		Cluster:           r.cluster,
		NodeId:            r.nodeID,
		Role:              r.role,
		AppliedRevision:   rev,
		Acked:             nack == "",
		NackReason:        nack,
		RatelimitDegraded: degraded,
		ObservedAt:        timestamppb.Now(),
	})
}
