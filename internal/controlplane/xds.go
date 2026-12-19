package controlplane

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	xdscompiler "github.com/lgc202/ingate/internal/controlplane/xds/compiler"
	xdsreconciler "github.com/lgc202/ingate/internal/controlplane/xds/reconciler"
	xdsserver "github.com/lgc202/ingate/internal/controlplane/xds/server"
	"github.com/lgc202/ingate/internal/pkg/notifier"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

type configStoreSnapshotAdapter struct {
	store *configstore.Store
}

type releaseAdapter struct {
	store *configstore.Store
}

type statusAdapter struct {
	store *opsstore.Store
}

func wireXDS(
	ctx context.Context,
	cfg Config,
	opts RunOptions,
	cfgStore *configstore.Store,
	opsStore *opsstore.Store,
	bus notifier.Notifier,
	logger *slog.Logger,
) ([]serve.Runner, func() error, error) {
	pub := xdsserver.NewPublisher(xdscompiler.Options{
		EdgeSyncSocket: cfg.Dataplane.EdgeSyncSocket,
		EdgeALSSocket:  cfg.Dataplane.EdgeALSSocket,
		AISocket:       cfg.Dataplane.AISocket,
		AIEgressSocket: cfg.Dataplane.AIEgressSocket,
		SystemCABundle: cfg.Dataplane.SystemCABundle,
	})

	var security *xdsserver.Security
	if cfg.XDS.CertificateFile != "" {
		var err error
		security, err = xdsserver.LoadSecurity(xdsserver.SecurityConfig{
			CertificateFile: cfg.XDS.CertificateFile,
			PrivateKeyFile:  cfg.XDS.PrivateKeyFile,
			ClientCAFile:    cfg.XDS.ClientCAFile,
			Clients:         cfg.XDS.Clients,
		})
		if err != nil {
			return nil, nil, err
		}
	}

	var flusher xdsserver.NodeStatusFlusher
	if opsStore != nil {
		flusher = func(flushCtx context.Context, nodes []xdsserver.NodeHeartbeat) error {
			rows := make([]opsstore.NodeStatus, len(nodes))
			for i, n := range nodes {
				rows[i] = opsstore.NodeStatus{
					Cluster:           n.Cluster,
					NodeID:            n.NodeID,
					Role:              n.Role,
					AppliedRevision:   n.AppliedRevision,
					Acked:             n.Acked,
					NackReason:        n.NACKReason,
					RateLimitDegraded: n.RateLimitDegraded,
					LastSeenAt:        n.LastSeen,
				}
			}

			return opsStore.UpsertNodeStatuses(flushCtx, rows)
		}
	}

	ctrlSvc := xdsserver.NewControlService(xdsserver.ControlServiceOptions{
		Publisher: pub,
		Security:  security,
		Flusher:   flusher,
		Logger:    logger,
	})

	var (
		source   xdsreconciler.SnapshotSource
		releases xdsreconciler.ReleaseRecorder
		statuses xdsreconciler.StatusRecorder
	)
	if opts.DeclarativeFile != "" {
		yamlSrc, err := xdsreconciler.NewYAMLSource(opts.DeclarativeFile)
		if err != nil {
			return nil, nil, err
		}

		source = yamlSrc
	} else {
		source = &configStoreSnapshotAdapter{store: cfgStore}
		releases = &releaseAdapter{store: cfgStore}
		if opsStore != nil {
			statuses = &statusAdapter{store: opsStore}
		}
	}

	rec, err := xdsreconciler.New(xdsreconciler.Options{
		Cluster:   cfg.Cluster,
		Source:    source,
		Notifier:  bus,
		Publisher: pub,
		Releases:  releases,
		Statuses:  statuses,
		Logger:    logger,
	})
	if err != nil {
		return nil, nil, err
	}

	grpcSrv := xdsserver.New(ctx, xdsserver.Options{
		Address:         cfg.XDS.Address,
		Publisher:       pub,
		ControlService:  ctrlSvc,
		Security:        security,
		AllowInsecureAI: cfg.XDS.AllowInsecureAI,
		Logger:          logger,
	})

	return []serve.Runner{rec, ctrlSvc, grpcSrv}, pub.CheckReady, nil
}

func (a *configStoreSnapshotAdapter) LoadIfChanged(ctx context.Context, cluster string, lastTag string) (resource.Snapshot, string, bool, error) {
	lastWM := parseWatermarkTag(lastTag)
	snap, nextWM, changed, err := a.store.LoadIfChanged(ctx, cluster, lastWM)
	if err != nil {
		return resource.Snapshot{}, "", false, err
	}

	return snap, formatWatermarkTag(nextWM), changed, nil
}

func (a *releaseAdapter) SaveReleaseSnapshot(ctx context.Context, cluster string, revision int64, snapshot resource.Snapshot) error {
	snapshot.Cluster = cluster
	snapshot.Revision = revision

	return a.store.SaveReleaseSnapshot(ctx, snapshot)
}

func (a *statusAdapter) UpsertResourceStatus(ctx context.Context, status xdscompiler.ResourceStatus) error {
	return a.store.UpsertResourceStatus(ctx, status.Cluster, status.ResourceKind, status.Namespace, status.Name, status.Status)
}

func formatWatermarkTag(wm configstore.Watermark) string {
	return fmt.Sprintf("%d:%d:%d", wm.Count, wm.XorRevision, wm.MaxRevision)
}

func parseWatermarkTag(tag string) configstore.Watermark {
	parts := strings.Split(tag, ":")
	if len(parts) != 3 {
		return configstore.Watermark{}
	}

	c, err1 := strconv.ParseInt(parts[0], 10, 64)
	x, err2 := strconv.ParseInt(parts[1], 10, 64)
	m, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return configstore.Watermark{}
	}

	return configstore.Watermark{Initialized: true, Count: c, XorRevision: x, MaxRevision: m}
}
