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

	"github.com/lgc202/ingate/internal/adminapi/migration"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	mysqlclient "github.com/lgc202/ingate/internal/pkg/mysql"
	"github.com/lgc202/ingate/internal/pkg/projection"
)

func TestMCPRouteBackendFilterMySQL(t *testing.T) {
	dsn := os.Getenv("INGATE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set INGATE_MYSQL_TEST_DSN to a disposable MySQL database; this test applies Admin API migrations")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := migration.Up(ctx, dsn); err != nil {
		t.Fatalf("migration.Up() error = %v, want nil", err)
	}

	db, err := mysqlclient.Open(&pkgconf.MySQL{
		Dsn:                   dsn,
		MaxOpenConnections:    2,
		MaxIdleConnections:    1,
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
	namespace := fmt.Sprintf("route-integration-%d", time.Now().UnixNano())
	refs := []projection.MCPRouteBackendRef{
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
	}
	for _, route := range []projection.MCPRoute{
		{Namespace: namespace, Name: "aggregate", BackendRefs: refs},
		{Namespace: namespace, Name: "single", BackendRefs: []projection.MCPRouteBackendRef{{Name: "mcp-search", ToolPrefix: "mcp-search"}}},
		{Namespace: namespace + "-other", Name: "aggregate", BackendRefs: refs},
	} {
		route.Parents = []projection.RouteParent{{Name: "edge"}}
		route.Path = "/mcp"
		route.Version = "1"
		route.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
			defer cancel()
			if err := store.DeleteMCPRoute(cleanupCtx, route.Namespace, route.Name); err != nil {
				t.Errorf("DeleteMCPRoute(%q, %q) error = %v, want nil", route.Namespace, route.Name, err)
			}
		})

		if err := store.UpsertMCPRoute(ctx, route); err != nil {
			t.Fatalf("UpsertMCPRoute(%q, %q) error = %v, want nil", route.Namespace, route.Name, err)
		}
	}

	stored, err := store.GetMCPRoute(ctx, namespace, "aggregate")
	if err != nil {
		t.Fatalf("GetMCPRoute(aggregate) error = %v, want nil", err)
	}

	if diff := cmp.Diff(refs, stored.BackendRefs); diff != "" {
		t.Errorf("GetMCPRoute(aggregate) backend refs mismatch (-want +got):\n%s", diff)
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
			got, err := store.ListMCPRoutes(ctx, projection.RouteListParams{
				Namespace: namespace, PageSize: 10, PageNum: 1, GatewayName: "edge", BackendName: tt.backend,
			})
			if err != nil {
				t.Fatalf("ListMCPRoutes(backendName=%q) error = %v, want nil", tt.backend, err)
			}

			var names []string
			for _, route := range got.Items {
				names = append(names, route.Name)
			}

			if diff := cmp.Diff(tt.names, names); diff != "" {
				t.Errorf("ListMCPRoutes(backendName=%q) names mismatch (-want +got):\n%s", tt.backend, diff)
			}

			if got.TotalCount != int64(len(tt.names)) {
				t.Errorf("ListMCPRoutes(backendName=%q) total = %d, want %d", tt.backend, got.TotalCount, len(tt.names))
			}
		})
	}
}
