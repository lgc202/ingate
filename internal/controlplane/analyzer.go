package controlplane

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/lgc202/ingate/internal/controlplane/analyzer"
	"github.com/lgc202/ingate/internal/controlplane/store/obsstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

func wireAnalyzer(cfg Config, obsStore *obsstore.Store, opsStore *opsstore.Store, logger *slog.Logger) (serve.Runner, func() error, error) {
	var (
		src    analyzer.EventSource
		closer func() error
	)

	switch strings.ToLower(strings.TrimSpace(cfg.Analyzer.Source)) {
	case "kafka":
		ks, err := analyzer.NewKafkaSource(cfg.Cluster, cfg.Analyzer.KafkaBrokers, cfg.Analyzer.KafkaGroup, cfg.Analyzer.KafkaTopic)
		if err != nil {
			return nil, nil, err
		}

		src = ks
		closer = func() error { ks.Close(); return nil }
	case "", "clickhouse":
		if obsStore != nil {
			src = analyzer.NewClickHouseSource(cfg.Cluster, cfg.Analyzer.Namespaces, obsStore.List)
		}
	default:
		return nil, nil, fmt.Errorf("unsupported analyzer.source %q", cfg.Analyzer.Source)
	}

	var onFlush analyzer.FlushFunc
	if opsStore != nil {
		onFlush = func(ctx context.Context, assets []analyzer.APIAsset, profiles []analyzer.AccountProfile) error {
			if err := opsStore.UpsertAPIAssets(ctx, toOpsAPIAssets(assets)); err != nil {
				return err
			}

			return opsStore.UpsertAccountProfiles(ctx, toOpsAccountProfiles(profiles))
		}
	}

	return analyzer.New(analyzer.Options{
		MaxPathSlots: cfg.Analyzer.MaxPathSlots,
		PollInterval: cfg.Analyzer.PollIntervalDuration(),
		Source:       src,
		OnFlush:      onFlush,
		Logger:       logger,
	}), closer, nil
}

func toOpsAPIAssets(assets []analyzer.APIAsset) []opsstore.APIAsset {
	rows := make([]opsstore.APIAsset, len(assets))
	for i, asset := range assets {
		rows[i] = opsstore.APIAsset{
			Cluster:        asset.Cluster,
			Namespace:      asset.Namespace,
			Host:           asset.Host,
			Method:         asset.Method,
			PathTemplate:   asset.PathTemplate,
			SampleCount:    asset.SampleCount,
			ErrorCount:     asset.ErrorCount,
			SuspectedLogin: asset.SuspectedLogin,
			SuggestedRule:  asset.SuggestedRule,
			FirstSeenAt:    asset.FirstSeenAt,
			LastSeenAt:     asset.LastSeenAt,
		}
	}

	return rows
}

func toOpsAccountProfiles(profiles []analyzer.AccountProfile) []opsstore.AccountProfile {
	rows := make([]opsstore.AccountProfile, len(profiles))
	for i, profile := range profiles {
		rows[i] = opsstore.AccountProfile{
			Cluster:       profile.Cluster,
			Namespace:     profile.Namespace,
			Principal:     profile.Principal,
			TotalRequests: profile.TotalRequests,
			ErrorRequests: profile.ErrorRequests,
			LastPath:      profile.LastPath,
			LastSeenAt:    profile.LastSeenAt,
		}
	}

	return rows
}
