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
	dbgen "github.com/lgc202/ingate/internal/pkg/db/gen"
	"github.com/lgc202/ingate/internal/pkg/db/jsonb"
	"github.com/lgc202/ingate/internal/pkg/postgres"
)

type projectionRow struct {
	ID          int64
	DisplayName string
	UpdatedAt   time.Time
}

type projectionWrite struct {
	table  string
	upsert func(context.Context, string) error
	delete func(context.Context, string, string) error
}

func TestProjectionUpsertsPostgres(t *testing.T) {
	dsn := os.Getenv("INGATE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set INGATE_POSTGRES_TEST_DSN to a disposable PostgreSQL database; this test applies Admin API migrations")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	configPath := filepath.Join(t.TempDir(), "postgres.yaml")
	if err := os.WriteFile(configPath, fmt.Appendf(nil, "postgres:\n  dsn: %q\n", dsn), 0o600); err != nil {
		t.Fatalf("write PostgreSQL-only config: %v", err)
	}

	if err := adminapi.Migrate(ctx, configPath); err != nil {
		t.Fatalf("Migrate(PostgreSQL-only config) error = %v, want nil", err)
	}

	pool, err := postgres.Open(ctx, &pkgconf.Postgres{
		Dsn:                   dsn,
		MaxConnections:        4,
		MinConnections:        1,
		ConnectionMaxLifetime: durationpb.New(time.Minute),
		ConnectionMaxIdleTime: durationpb.New(time.Minute),
	})
	if err != nil {
		t.Fatalf("postgres.Open() error = %v, want nil", err)
	}

	t.Cleanup(pool.Close)

	queries := dbgen.New(pool)
	namespace := fmt.Sprintf("projection-integration-%d", time.Now().UnixNano())
	stale := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	const name = "edge"

	for _, tt := range projectionWriters(queries, namespace, name, stale) {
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

			var before projectionRow
			query := "SELECT id, display_name, updated_at FROM " + tt.table + " WHERE namespace = $1 AND name = $2"
			if err := pool.QueryRow(ctx, query, namespace, name).Scan(&before.ID, &before.DisplayName, &before.UpdatedAt); err != nil {
				t.Fatalf("read %s after concurrent upserts: %v", tt.table, err)
			}

			if !before.UpdatedAt.After(stale) {
				t.Errorf("%s upsert updated_at = %v, want later than supplied %v", tt.table, before.UpdatedAt, stale)
			}

			if err := tt.upsert(ctx, "final"); err != nil {
				t.Fatalf("upsert %s final values: %v", tt.table, err)
			}

			var after projectionRow
			if err := pool.QueryRow(ctx, query, namespace, name).Scan(&after.ID, &after.DisplayName, &after.UpdatedAt); err != nil {
				t.Fatalf("read %s after upsert: %v", tt.table, err)
			}

			if after.ID != before.ID || after.DisplayName != "final" || !after.UpdatedAt.After(before.UpdatedAt) {
				t.Errorf("%s after update = %+v, want same ID as %+v, display name final, and later updated_at", tt.table, after, before)
			}

			switch tt.table {
			case "gateways":
				gateway, err := queries.GetGateway(ctx, dbgen.GetGatewayParams{Namespace: namespace, Name: name})
				if err != nil || len(gateway.Listeners) != 1 || gateway.Listeners[0].Name != "final" {
					t.Errorf("GetGateway(after upsert) = %+v, %v, want only the final listener", gateway, err)
				}
			case "backends":
				backend, err := queries.GetBackend(ctx, dbgen.GetBackendParams{Namespace: namespace, Name: name})
				if err != nil || len(backend.Endpoints) != 1 || backend.Endpoints[0].Address != "final" {
					t.Errorf("GetBackend(after upsert) = %+v, %v, want only the final endpoint", backend, err)
				}
			case "httproutes":
				checkHTTPRouteRateLimitProjection(t, ctx, queries, namespace, name)
			}
		})
	}
}

func checkHTTPRouteRateLimitProjection(t *testing.T, ctx context.Context, q *dbgen.Queries, namespace, name string) {
	t.Helper()

	route, err := q.GetHTTPRoute(ctx, dbgen.GetHTTPRouteParams{Namespace: namespace, Name: name})
	if err != nil {
		t.Fatalf("GetHTTPRoute before checking rate limit: %v", err)
	}

	config := &jsonb.HTTPRouteRateLimit{
		FailureMode: "FailClosed",
		Rules: []jsonb.HTTPRouteRateLimitRule{
			{Name: "minute", Metric: "Requests", Window: "Minute", Limit: 600},
			{Name: "burst", Metric: "Requests", Window: "Second", Limit: 20},
		},
	}
	for _, want := range []*jsonb.HTTPRouteRateLimit{config, nil} {
		err := q.UpsertHTTPRoute(ctx, dbgen.UpsertHTTPRouteParams{
			Namespace:   route.Namespace,
			Name:        route.Name,
			DisplayName: route.DisplayName,
			Parents:     route.Parents,
			Rules:       route.Rules,
			RateLimit:   want,
			Version:     route.Version,
			CreatedAt:   route.CreatedAt,
		})
		if err != nil {
			t.Fatalf("UpsertHTTPRoute with rate limit %v: %v", want, err)
		}

		items, err := q.ListHTTPRoutes(ctx, dbgen.ListHTTPRoutesParams{Namespace: namespace, PageLimit: 1, PageOffset: 0})
		if err != nil {
			t.Fatalf("ListHTTPRoutes after setting rate limit: %v", err)
		}

		if len(items) != 1 {
			t.Fatalf("ListHTTPRoutes returned %d rows, want one row", len(items))
		}

		if diff := cmp.Diff(want, items[0].RateLimit); diff != "" {
			t.Errorf("HTTPRoute rate limit mismatch (-want +got):\n%s", diff)
		}
	}
}

func projectionWriters(q *dbgen.Queries, namespace, name string, stamp time.Time) []projectionWrite {
	return []projectionWrite{
		{
			table: "gateways",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteGateway(ctx, dbgen.DeleteGatewayParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertGateway(ctx, dbgen.UpsertGatewayParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
					Listeners: []jsonb.GatewayListener{{Name: label, Protocol: "HTTP", Port: 8080}},
				})
			},
		},
		{
			table: "backends",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteBackend(ctx, dbgen.DeleteBackendParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertBackend(ctx, dbgen.UpsertBackendParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
					Endpoints: []jsonb.BackendEndpoint{{Address: label, Port: 8080, Weight: 1}},
				})
			},
		},
		{
			table: "httproutes",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteHTTPRoute(ctx, dbgen.DeleteHTTPRouteParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertHTTPRoute(ctx, dbgen.UpsertHTTPRouteParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
					Parents: []jsonb.RouteParent{}, Rules: []jsonb.HTTPRouteRule{},
				})
			},
		},
		{
			table: "mcproutes",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteMCPRoute(ctx, dbgen.DeleteMCPRouteParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertMCPRoute(ctx, dbgen.UpsertMCPRouteParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
					Parents: []jsonb.RouteParent{}, BackendRefs: []jsonb.MCPRouteBackendRef{},
				})
			},
		},
		{
			table: "modelroutes",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteModelRoute(ctx, dbgen.DeleteModelRouteParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertModelRoute(ctx, dbgen.UpsertModelRouteParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
					Parents: []jsonb.RouteParent{}, Rules: []jsonb.ModelRouteRule{},
				})
			},
		},
		{
			table: "aibackends",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteAIBackend(ctx, dbgen.DeleteAIBackendParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertAIBackend(ctx, dbgen.UpsertAIBackendParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
				})
			},
		},
		{
			table: "mcpbackends",
			delete: func(ctx context.Context, ns, n string) error {
				return q.DeleteMCPBackend(ctx, dbgen.DeleteMCPBackendParams{Namespace: ns, Name: n})
			},
			upsert: func(ctx context.Context, label string) error {
				return q.UpsertMCPBackend(ctx, dbgen.UpsertMCPBackendParams{
					Namespace: namespace, Name: name, DisplayName: label, CreatedAt: stamp,
				})
			},
		},
	}
}
