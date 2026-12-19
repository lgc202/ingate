// Package analyzer 实现控制面异步可观测与 API/账号安全分析引擎。
//
// 本包通过 5 万槽位有界 LRU 聚簇表对访问日志执行路径归一化、疑似登录接口识别、
// 规则草案建议以及业务账号访问画像聚合，并通过组合根注入的回调将增量结果落盘到运维存储。
package analyzer

import (
	"context"
	"log/slog"
	"time"
)

const (
	defaultMaxPathSlots = 50_000
	defaultPollInterval = 30 * time.Second
)

// APIAsset 描述分析器在单批微批中聚合出的 API 资产增量条目。
type APIAsset struct {
	Cluster        string
	Namespace      string
	Host           string
	Method         string
	PathTemplate   string
	SampleCount    int64
	ErrorCount     int64
	SuspectedLogin bool
	SuggestedRule  string
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
}

// AccountProfile 描述分析器在单批微批中聚合出的业务账号访问画像增量条目。
type AccountProfile struct {
	Cluster       string
	Namespace     string
	Principal     string
	TotalRequests int64
	ErrorRequests int64
	LastPath      string
	LastSeenAt    time.Time
}

// FlushFunc 将有界聚合器产出的增量 API 资产与账号画像写入持久化存储。
type FlushFunc func(ctx context.Context, assets []APIAsset, profiles []AccountProfile) error

// Stats 暴露分析器有界聚簇表的当前运行指标。
type Stats struct {
	ActivePathSlots    int
	ActiveAccountSlots int
	EvictedPaths       int64
	SuspectedLogins    int
}

// Options 配置分析器的有界内存槽位上限、微批周期、事件源与落盘回调。
type Options struct {
	MaxPathSlots int
	MaxAccounts  int
	PollInterval time.Duration
	Source       EventSource
	OnFlush      FlushFunc
	Logger       *slog.Logger
}

// Analyzer 实现 serve.Runner，用于异步消费可观测流并执行有界内存 API 资产与账号分析。
type Analyzer struct {
	aggregator   *boundedAggregator
	pollInterval time.Duration
	source       EventSource
	onFlush      FlushFunc
	logger       *slog.Logger
}

// New 构造有界内存异步分析器。
func New(opts Options) *Analyzer {
	interval := opts.PollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Analyzer{
		aggregator:   newBoundedAggregator(opts.MaxPathSlots, opts.MaxAccounts),
		pollInterval: interval,
		source:       opts.Source,
		onFlush:      opts.OnFlush,
		logger:       logger,
	}
}

// Run 启动分析器微批循环直至 Context 取消，退出前尽力完成末次增量刷盘。
func (a *Analyzer) Run(ctx context.Context) error {
	a.logger.InfoContext(ctx, "control plane analyzer started",
		"max_path_slots", a.aggregator.maxPathSlots,
		"poll_interval", a.pollInterval,
		"has_source", a.source != nil)

	ticker := time.NewTicker(a.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if err := a.Flush(flushCtx); err != nil {
				a.logger.Warn("final analyzer flush failed", "error", err)
			}

			cancel()

			return nil
		case <-ticker.C:
			if err := a.Step(ctx); err != nil {
				a.logger.WarnContext(ctx, "analyzer micro-batch failed", "error", err)
			}
		}
	}
}

// Step 拉取一个微批事件并聚合刷盘。
func (a *Analyzer) Step(ctx context.Context) error {
	if a.source == nil {
		return nil
	}

	events, err := a.source.Fetch(ctx)
	if err != nil {
		return err
	}

	if len(events) == 0 {
		return nil
	}

	return a.ProcessBatch(ctx, events)
}

// ProcessBatch 处理给定事件批次并将本批增量聚合结果刷盘。
func (a *Analyzer) ProcessBatch(ctx context.Context, events []Event) error {
	for _, ev := range events {
		a.aggregator.Record(ev)
	}

	return a.Flush(ctx)
}

// Flush 取出尚未落盘的增量 API 资产与账号画像并调用 OnFlush 回调。
func (a *Analyzer) Flush(ctx context.Context) error {
	assets, profiles := a.aggregator.DrainDeltas()
	if len(assets) == 0 && len(profiles) == 0 {
		return nil
	}

	if a.onFlush == nil {
		return nil
	}

	return a.onFlush(ctx, assets, profiles)
}

// SnapshotStats 返回当前有界聚簇表的活跃槽位、淘汰数与疑似登录接口数。
func (a *Analyzer) SnapshotStats() Stats {
	return a.aggregator.Stats()
}
