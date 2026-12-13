//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/adminapi"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	mysqlclient "github.com/lgc202/ingate/internal/pkg/mysql"
	"github.com/lgc202/ingate/internal/pkg/projection"
)

type projectionRow struct {
	ID          uint64
	DisplayName string
	UpdatedAt   time.Time
}

type projectionWrite struct {
	table  string
	upsert func(context.Context, string) error
	delete func(context.Context, string, string) error
}

func TestProjectionUpsertsMySQL(t *testing.T) {
	dsn := os.Getenv("INGATE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set INGATE_MYSQL_TEST_DSN to a disposable MySQL database; this test applies Admin API migrations")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	configPath := filepath.Join(t.TempDir(), "mysql.yaml")
	if err := os.WriteFile(configPath, fmt.Appendf(nil, "mysql:\n  dsn: %q\n", dsn), 0o600); err != nil {
		t.Fatalf("write MySQL-only config: %v", err)
	}

	if err := adminapi.Migrate(ctx, configPath); err != nil {
		t.Fatalf("Migrate(MySQL-only config) error = %v, want nil", err)
	}

	db, err := mysqlclient.Open(&pkgconf.MySQL{
		Dsn:                   dsn,
		MaxOpenConnections:    4,
		MaxIdleConnections:    2,
		ConnectionMaxLifetime: durationpb.New(time.Minute),
		ConnectionMaxIdleTime: durationpb.New(time.Minute),
	})
	if err != nil {
		t.Fatalf("mysql.Open() error = %v, want nil", err)
	}

	pool, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("pool.Close() error = %v, want nil", err)
		}
	})
	store := projection.New(db)
	namespace := fmt.Sprintf("projection-integration-%d", time.Now().UnixNano())
	stale := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	const name = "edge"

	for _, tt := range projectionWriters(store, namespace, name, stale) {
		t.Run(tt.table, func(t *testing.T) {
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
				defer cancel()
				if err := tt.delete(cleanup, namespace, name); err != nil {
					t.Errorf("delete %s projection: %v", tt.table, err)
				}
			})
			start := make(chan struct{})
			group, groupCtx := errgroup.WithContext(ctx)
			for _, label := range []string{"first", "second"} {
				group.Go(func() error {
					<-start

					return tt.upsert(groupCtx, label)
				})
			}

			close(start)
			if err := group.Wait(); err != nil {
				t.Fatalf("concurrent %s upserts error = %v, want nil", tt.table, err)
			}

			var before []projectionRow
			query := db.WithContext(ctx).Table(tt.table).Where("namespace = ? AND name = ?", namespace, name)
			if err := query.Find(&before).Error; err != nil || len(before) != 1 {
				t.Fatalf("%s upsert rows = %v, %v, want one row", tt.table, before, err)
			}

			if !before[0].UpdatedAt.After(stale) {
				t.Errorf("%s upsert updated_at = %v, want later than supplied %v", tt.table, before[0].UpdatedAt, stale)
			}

			if err := tt.upsert(ctx, "final"); err != nil {
				t.Fatalf("upsert %s final values: %v", tt.table, err)
			}

			var after projectionRow
			if err := query.Take(&after).Error; err != nil {
				t.Fatalf("read %s after upsert: %v", tt.table, err)
			}

			if after.ID != before[0].ID || after.DisplayName != "final" || !after.UpdatedAt.After(before[0].UpdatedAt) {
				t.Errorf("%s after update = %+v, want same ID as %+v, display name final, and later updated_at", tt.table, after, before[0])
			}

			switch tt.table {
			case "gateways":
				gateway, err := store.GetGateway(ctx, namespace, name)
				if err != nil || len(gateway.Listeners) != 1 || gateway.Listeners[0].Name != "final" {
					t.Errorf("GetGateway(after upsert) = %+v, %v, want only the final listener", gateway, err)
				}
			case "backends":
				backend, err := store.GetBackend(ctx, namespace, name)
				if err != nil || len(backend.Endpoints) != 1 || backend.Endpoints[0].Address != "final" {
					t.Errorf("GetBackend(after upsert) = %+v, %v, want only the final endpoint", backend, err)
				}
			case "httproutes":
				checkHTTPRouteRateLimitProjection(t, ctx, store, namespace, name)
			}
		})
	}
}

func checkHTTPRouteRateLimitProjection(t *testing.T, ctx context.Context, store *projection.Store, namespace, name string) {
	t.Helper()

	route, err := store.GetHTTPRoute(ctx, namespace, name)
	if err != nil {
		t.Fatalf("GetHTTPRoute before checking rate limit: %v", err)
	}

	config := &projection.HTTPRouteRateLimit{
		FailureMode: "FailClosed",
		Rules: []projection.HTTPRouteRateLimitRule{
			{Name: "minute", Metric: "Requests", Window: "Minute", Limit: 600},
			{Name: "burst", Metric: "Requests", Window: "Second", Limit: 20},
		},
	}
	for _, want := range []*projection.HTTPRouteRateLimit{config, nil} {
		route.RateLimit = want
		if err := store.UpsertHTTPRoute(ctx, route); err != nil {
			t.Fatalf("UpsertHTTPRoute with rate limit %v: %v", want, err)
		}

		page, err := store.ListHTTPRoutes(ctx, projection.RouteListParams{Namespace: namespace, PageSize: 1, PageNum: 1})
		if err != nil {
			t.Fatalf("ListHTTPRoutes after setting rate limit: %v", err)
		}

		if page.TotalCount != 1 || len(page.Items) != 1 {
			t.Fatalf("ListHTTPRoutes returned %d rows and total %d, want one row", len(page.Items), page.TotalCount)
		}

		if diff := cmp.Diff(want, page.Items[0].RateLimit); diff != "" {
			t.Errorf("HTTPRoute rate limit mismatch (-want +got):\n%s", diff)
		}
	}
}

func projectionWriters(store *projection.Store, namespace, name string, stamp time.Time) []projectionWrite {
	return []projectionWrite{
		{table: "gateways", delete: store.DeleteGateway, upsert: func(ctx context.Context, label string) error {
			return store.UpsertGateway(ctx, projection.Gateway{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
				Listeners: []projection.GatewayListener{{Name: label, Protocol: "HTTP", Port: 8080}},
			})
		}},
		{table: "backends", delete: store.DeleteBackend, upsert: func(ctx context.Context, label string) error {
			return store.UpsertBackend(ctx, projection.Backend{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
				Endpoints: []projection.BackendEndpoint{{Address: label, Port: 8080, Weight: 1}},
			})
		}},
		{table: "httproutes", delete: store.DeleteHTTPRoute, upsert: func(ctx context.Context, label string) error {
			return store.UpsertHTTPRoute(ctx, projection.HTTPRoute{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
				Parents: []projection.RouteParent{}, Rules: []projection.HTTPRouteRule{},
			})
		}},
		{table: "mcproutes", delete: store.DeleteMCPRoute, upsert: func(ctx context.Context, label string) error {
			return store.UpsertMCPRoute(ctx, projection.MCPRoute{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
				Parents: []projection.RouteParent{}, BackendRefs: []projection.MCPRouteBackendRef{},
			})
		}},
		{table: "modelroutes", delete: store.DeleteModelRoute, upsert: func(ctx context.Context, label string) error {
			return store.UpsertModelRoute(ctx, projection.ModelRoute{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
				Parents: []projection.RouteParent{}, Rules: []projection.ModelRouteRule{},
			})
		}},
		{table: "aibackends", delete: store.DeleteAIBackend, upsert: func(ctx context.Context, label string) error {
			return store.UpsertAIBackend(ctx, projection.AIBackend{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
			})
		}},
		{table: "mcpbackends", delete: store.DeleteMCPBackend, upsert: func(ctx context.Context, label string) error {
			return store.UpsertMCPBackend(ctx, projection.MCPBackend{
				Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp, UpdatedAt: stamp,
			})
		}},
	}
}
