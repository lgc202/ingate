// Package reconciler 实现控制面水平触发配置调谐循环与 DB-less 声明式 YAML 快照源。
package reconciler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/notifier"
)

const (
	defaultFallbackInterval = 15 * time.Second
	defaultDebounceWindow   = 150 * time.Millisecond
)

// SnapshotSource 为调谐器提供只读集群快照加载能力（如 PostgreSQL configstore 或 DB-less YAML）。
type SnapshotSource interface {
	LoadIfChanged(ctx context.Context, cluster string, lastTag string) (resource.Snapshot, string, bool, error)
}

// SnapshotPublisher 将不可变配置快照编译并发布到 xDS 快照缓存。
type SnapshotPublisher interface {
	Publish(ctx context.Context, snapshot resource.Snapshot) (compiler.CompileReport, error)
}

// ReleaseRecorder 持久化每次成功发布对应的不可变快照，供回滚与故障恢复使用。
type ReleaseRecorder interface {
	SaveReleaseSnapshot(ctx context.Context, cluster string, revision int64, snapshot resource.Snapshot) error
}

// StatusRecorder 将编译得到的资源收敛态异步写入运行态存储。
type StatusRecorder interface {
	UpsertResourceStatus(ctx context.Context, status compiler.ResourceStatus) error
}

// Options 配置 Reconciler 的依赖与调谐周期。
type Options struct {
	Cluster          string
	Source           SnapshotSource
	Notifier         notifier.Notifier
	Publisher        SnapshotPublisher
	Releases         ReleaseRecorder
	Statuses         StatusRecorder
	FallbackInterval time.Duration
	DebounceWindow   time.Duration
	Logger           *slog.Logger
}

// Reconciler 实现水平触发调谐循环，作为 serve.Runner 运行。
type Reconciler struct {
	cluster          string
	source           SnapshotSource
	notifier         notifier.Notifier
	publisher        SnapshotPublisher
	releases         ReleaseRecorder
	statuses         StatusRecorder
	fallbackInterval time.Duration
	debounceWindow   time.Duration
	logger           *slog.Logger
}

// New 构造配置调谐器并校验必需依赖。
func New(opts Options) (*Reconciler, error) {
	if opts.Source == nil {
		return nil, errors.New("reconciler snapshot source is required")
	}

	if opts.Publisher == nil {
		return nil, errors.New("reconciler publisher is required")
	}

	fallbackInterval := opts.FallbackInterval
	if fallbackInterval <= 0 {
		fallbackInterval = defaultFallbackInterval
	}

	debounceWindow := opts.DebounceWindow
	if debounceWindow <= 0 {
		debounceWindow = defaultDebounceWindow
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Reconciler{
		cluster:          gateway.NormalizeCluster(opts.Cluster),
		source:           opts.Source,
		notifier:         opts.Notifier,
		publisher:        opts.Publisher,
		releases:         opts.Releases,
		statuses:         opts.Statuses,
		fallbackInterval: fallbackInterval,
		debounceWindow:   debounceWindow,
		logger:           logger,
	}, nil
}

// Run 启动水平触发调谐循环：启动时全量同步一次，随后结合变更唤醒、防抖合并与保底巡检持续收敛。
func (r *Reconciler) Run(ctx context.Context) error {
	var lastTag string
	lastTag = r.reconcileOnce(ctx, lastTag)

	var notifyCh <-chan struct{}
	if r.notifier != nil {
		ch, err := r.notifier.Subscribe(ctx)
		if err != nil {
			return fmt.Errorf("subscribe config change notifier: %w", err)
		}

		notifyCh = ch
	}

	fallback := time.NewTicker(r.fallbackInterval)
	defer fallback.Stop()

	var debounceTimer *time.Timer
	var debounceCh <-chan time.Time
	defer func() {
		if debounceTimer != nil {
			debounceTimer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-notifyCh:
			if !ok {
				notifyCh = nil
				continue
			}

			if debounceTimer == nil {
				debounceTimer = time.NewTimer(r.debounceWindow)
				debounceCh = debounceTimer.C
			}
		case <-debounceCh:
			debounceTimer = nil
			debounceCh = nil
			lastTag = r.reconcileOnce(ctx, lastTag)
		case <-fallback.C:
			lastTag = r.reconcileOnce(ctx, lastTag)
		}
	}
}

func (r *Reconciler) reconcileOnce(ctx context.Context, lastTag string) string {
	snapshot, nextTag, changed, err := r.source.LoadIfChanged(ctx, r.cluster, lastTag)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.ErrorContext(ctx, "load config snapshot failed", "cluster", r.cluster, "error", err)
		}

		return lastTag
	}

	if !changed {
		return nextTag
	}

	report, err := r.publisher.Publish(ctx, snapshot)
	r.recordStatuses(ctx, report.ResourceStatuses)
	if err != nil {
		r.logger.ErrorContext(ctx, "publish compiled snapshot failed, keeping last-known-good",
			"cluster", r.cluster, "revision", snapshot.Revision, "error", err)

		return lastTag
	}

	if r.releases != nil {
		rev := report.Revision
		if rev == 0 {
			rev = snapshot.Revision
		}

		if err := r.releases.SaveReleaseSnapshot(ctx, r.cluster, rev, snapshot); err != nil {
			r.logger.WarnContext(ctx, "save immutable release snapshot failed",
				"cluster", r.cluster, "revision", rev, "error", err)
		}
	}

	r.logger.InfoContext(ctx, "reconciled config snapshot",
		"cluster", r.cluster, "revision", snapshot.Revision, "tag", nextTag)

	return nextTag
}

func (r *Reconciler) recordStatuses(ctx context.Context, statuses []compiler.ResourceStatus) {
	if r.statuses == nil || len(statuses) == 0 {
		return
	}

	for _, status := range statuses {
		if err := r.statuses.UpsertResourceStatus(ctx, status); err != nil {
			r.logger.WarnContext(ctx, "persist resource status failed",
				"kind", status.ResourceKind, "namespace", status.Namespace, "name", status.Name, "error", err)
		}
	}
}
