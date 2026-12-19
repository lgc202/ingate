package controlplane

import (
	"context"
	"fmt"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lgc202/ingate/internal/controlplane/admin/server"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/obsstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

type grpcDiscoveryAdapter struct {
	client controlv1.ControlServiceClient
}

func wireAdmin(
	ctx context.Context,
	cfg Config,
	dbLess bool,
	cfgStore *configstore.Store,
	opsStore *opsstore.Store,
	obsStore *obsstore.Store,
	readinessCheck func() error,
	logger *slog.Logger,
) ([]serve.Runner, func() error, error) {
	var (
		discovery service.DiscoveryClient
		closer    func() error
	)
	if cfg.Discovery.EdgeAddress != "" {
		conn, err := grpc.NewClient(cfg.Discovery.EdgeAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return nil, nil, fmt.Errorf("dial edge discovery endpoint %q: %w", cfg.Discovery.EdgeAddress, err)
		}

		closer = conn.Close
		discovery = &grpcDiscoveryAdapter{client: controlv1.NewControlServiceClient(conn)}
	}

	var services *service.Set
	if !dbLess {
		services = service.NewSet(service.Deps{
			Cluster:   cfg.Cluster,
			Config:    cfgStore,
			Ops:       opsStore,
			Obs:       obsStore,
			Discovery: discovery,
			ReadOnly:  dbLess,
		})
		if err := services.Account.Bootstrap(ctx); err != nil {
			if closer != nil {
				_ = closer()
			}

			return nil, nil, fmt.Errorf("bootstrap initial admin account: %w", err)
		}
	}

	httpSrv := server.NewHTTP(services, server.HTTPOptions{
		Address:        cfg.HTTP.Address,
		RequestTimeout: cfg.HTTP.RequestTimeoutDuration(),
		ConsoleDir:     cfg.HTTP.ConsoleDir,
		ReadinessCheck: readinessCheck,
		Logger:         logger,
	})

	return []serve.Runner{httpSrv}, closer, nil
}

func (a *grpcDiscoveryAdapter) DiscoverModels(ctx context.Context, in *controlv1.DiscoverModelsRequest) (*controlv1.DiscoverModelsResponse, error) {
	return a.client.DiscoverModels(ctx, in)
}

func (a *grpcDiscoveryAdapter) DiscoverTools(ctx context.Context, in *controlv1.DiscoverToolsRequest) (*controlv1.DiscoverToolsResponse, error) {
	return a.client.DiscoverTools(ctx, in)
}
