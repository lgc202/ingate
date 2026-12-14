//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/durationpb"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
)

func TestMCPRouteBackendFilterPostgres(t *testing.T) {
	dsn := os.Getenv("INGATE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set INGATE_POSTGRES_TEST_DSN to a disposable PostgreSQL database; this test applies Admin API migrations")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	if err := postgres.Migrate(ctx, dsn); err != nil {
		t.Fatalf("postgres.Migrate() error = %v, want nil", err)
	}

	pool, err := postgres.Open(ctx, &pkgconf.Postgres{
		Dsn:                   dsn,
		MaxConnections:        2,
		MinConnections:        1,
		ConnectionMaxLifetime: durationpb.New(time.Minute),
		ConnectionMaxIdleTime: durationpb.New(time.Minute),
	})
	if err != nil {
		t.Fatalf("postgres.Open() error = %v, want nil", err)
	}

	t.Cleanup(pool.Close)

	q := dbgen.New(pool)
	namespace := fmt.Sprintf("route-integration-%d", time.Now().UnixNano())
	refs := []jsonb.MCPRouteBackendRef{
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
	}
	for _, route := range []dbgen.UpsertMCPRouteParams{
		{Namespace: namespace, Name: "aggregate", BackendRefs: refs},
		{Namespace: namespace, Name: "single", BackendRefs: []jsonb.MCPRouteBackendRef{{Name: "mcp-search", ToolPrefix: "mcp-search"}}},
		{Namespace: namespace + "-other", Name: "aggregate", BackendRefs: refs},
	} {
		route.Parents = []jsonb.RouteParent{{Name: "edge"}}
		route.Path = "/mcp"
		route.Version = "1"
		route.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
			defer cancel()
			if err := q.DeleteMCPRoute(cleanupCtx, dbgen.DeleteMCPRouteParams{Namespace: route.Namespace, Name: route.Name}); err != nil {
				t.Errorf("DeleteMCPRoute(%q, %q) error = %v, want nil", route.Namespace, route.Name, err)
			}
		})

		if err := q.UpsertMCPRoute(ctx, route); err != nil {
			t.Fatalf("UpsertMCPRoute(%q, %q) error = %v, want nil", route.Namespace, route.Name, err)
		}
	}

	stored, err := q.GetMCPRoute(ctx, dbgen.GetMCPRouteParams{Namespace: namespace, Name: "aggregate"})
	if err != nil {
		t.Fatalf("GetMCPRoute(aggregate) error = %v, want nil", err)
	}

	if diff := cmp.Diff(refs, stored.BackendRefs); diff != "" {
		t.Errorf("GetMCPRoute(aggregate) backend refs mismatch (-want +got):\n%s", diff)
	}

	gatewayFilter, err := postgres.GatewayFilter("edge")
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		backend string
		names   []string
	}{
		{backend: "mcp-search", names: []string{"aggregate", "single"}},
		{backend: "mcp-docs", names: []string{"aggregate"}},
		{backend: "docs"},
		{backend: "unrelated"},
	} {
		t.Run(tt.backend, func(t *testing.T) {
			backendFilter, err := postgres.BackendRefFilter(tt.backend)
			if err != nil {
				t.Fatal(err)
			}

			rows, err := q.ListMCPRoutes(ctx, dbgen.ListMCPRoutesParams{
				Namespace:     namespace,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
				PageLimit:     10,
				PageOffset:    0,
			})
			if err != nil {
				t.Fatalf("ListMCPRoutes(backendName=%q) error = %v, want nil", tt.backend, err)
			}

			total, err := q.CountMCPRoutes(ctx, dbgen.CountMCPRoutesParams{
				Namespace:     namespace,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
			})
			if err != nil {
				t.Fatalf("CountMCPRoutes(backendName=%q) error = %v, want nil", tt.backend, err)
			}

			var names []string
			for _, route := range rows {
				names = append(names, route.Name)
			}

			if diff := cmp.Diff(tt.names, names); diff != "" {
				t.Errorf("ListMCPRoutes(backendName=%q) names mismatch (-want +got):\n%s", tt.backend, diff)
			}

			if total != int64(len(tt.names)) {
				t.Errorf("CountMCPRoutes(backendName=%q) total = %d, want %d", tt.backend, total, len(tt.names))
			}
		})
	}
}
