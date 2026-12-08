package mysql

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/go-cmp/cmp"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"
)

func TestGetMCPBackend(t *testing.T) {
	store, mock := newResourceTestStore(t)
	want := MCPBackend{
		ID:          41,
		Namespace:   "team-a",
		Name:        "models",
		DisplayName: "MCP服务",
		BackendName: "network",
		Path:        "/mcp/",
		SecurityPolicy: &UpstreamSecurityPolicy{
			Type:   "APIKey",
			APIKey: &UpstreamAPIKeyAuth{SecretName: "upstream-key", Header: "X-API-Key", Prefix: ptr.To("")},
		},
		Version:   "9",
		CreatedAt: time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC),
	}
	mock.ExpectQuery("FROM `mcpbackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "models", 1).
		WillReturnRows(sqlmock.NewRows([]string{"namespace", "id", "name", "display_name", "backend_name", "path", "security_policy", "version", "created_at"}).
			AddRow("team-a", want.ID, want.Name, want.DisplayName, want.BackendName, want.Path, `{"type":"APIKey","apiKey":{"secretName":"upstream-key","header":"X-API-Key","prefix":""}}`, want.Version, want.CreatedAt))

	got, err := store.GetMCPBackend(t.Context(), "team-a", "models")
	if err != nil {
		t.Fatalf("GetMCPBackend(models) error = %v, want nil", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GetMCPBackend(models) mismatch (-want +got):\n%s", diff)
	}
}

func TestGetMCPBackendNotFound(t *testing.T) {
	store, mock := newResourceTestStore(t)
	mock.ExpectQuery("FROM `mcpbackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "missing", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
	got, err := store.GetMCPBackend(t.Context(), "team-a", "missing")
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("GetMCPBackend(missing) error = %v, want ErrNotFound and GORM cause", err)
	}

	if diff := cmp.Diff(MCPBackend{}, got); diff != "" {
		t.Errorf("GetMCPBackend(missing) returned partial state (-want +got):\n%s", diff)
	}
}

func TestUpsertMCPBackendReplacesEmptyValues(t *testing.T) {
	store, mock := newResourceTestStore(t)
	backend := MCPBackend{
		Namespace:   "team-a",
		Name:        "models",
		BackendName: "other-network",
		Path:        "/mcp",
		Version:     "9",
		CreatedAt:   time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC),
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id` FROM `mcpbackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "models", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(41))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `mcpbackends` SET `display_name`=?,`backend_name`=?,`path`=?,`security_policy`=?,`version`=?,`created_at`=?,`updated_at`=? WHERE `id` = ?")).
		WithArgs("", "other-network", "/mcp", nil, "9", backend.CreatedAt, sqlmock.AnyArg(), 41).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := store.UpsertMCPBackend(t.Context(), backend); err != nil {
		t.Errorf("UpsertMCPBackend(empty editable values) error = %v, want nil", err)
	}
}

func TestUpsertMCPBackendRollsBackWriteFailure(t *testing.T) {
	store, mock := newResourceTestStore(t)
	wantErr := errors.New("write unavailable")
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id` FROM `mcpbackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "models", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(41))
	mock.ExpectExec("UPDATE `mcpbackends` SET").WillReturnError(wantErr)
	mock.ExpectRollback()
	if err := store.UpsertMCPBackend(t.Context(), MCPBackend{Namespace: "team-a", Name: "models"}); !errors.Is(err, wantErr) {
		t.Errorf("UpsertMCPBackend(write failure) error = %v, want wrapped %v", err, wantErr)
	}
}

func TestListMCPBackendsFiltersAndPaginates(t *testing.T) {
	store, mock := newResourceTestStore(t)
	recordReadOnlyTransaction(t, store)
	want := MCPBackendPage{
		TotalCount: 3,
		Items: []MCPBackend{{
			Namespace:   "team-a",
			Name:        "second",
			DisplayName: "MCP%_!",
			BackendName: "network",
			Path:        "/mcp/",
			Version:     "9",
		}},
	}
	condition := "display_name LIKE ? ESCAPE '!'"
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `mcpbackends` WHERE namespace = ? AND "+condition)).
		WithArgs("team-a", "%MCP!%!_!!%").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `mcpbackends` WHERE namespace = ? AND "+condition+" ORDER BY name LIMIT ? OFFSET ?")).
		WithArgs("team-a", "%MCP!%!_!!%", 1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"namespace", "name", "display_name", "backend_name", "path", "version"}).
			AddRow("team-a", "second", "MCP%_!", "network", "/mcp/", "9"))
	mock.ExpectCommit()
	got, err := store.ListMCPBackends(t.Context(), ResourceListParams{Namespace: "team-a", PageSize: 1, PageNum: 2, DisplayName: "MCP%_!"})
	if err != nil {
		t.Fatalf("ListMCPBackends(filtered page 2) error = %v, want nil", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ListMCPBackends(filtered page 2) mismatch (-want +got):\n%s", diff)
	}
}

func TestListMCPBackendsReturnsNoPartialPageOnFailure(t *testing.T) {
	store, mock := newResourceTestStore(t)
	wantErr := errors.New("page unavailable")
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `mcpbackends` WHERE namespace = ?")).WithArgs("team-a").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery("FROM `mcpbackends` WHERE namespace = \\? ORDER BY name LIMIT").WithArgs("team-a", 50).WillReturnError(wantErr)
	mock.ExpectRollback()
	got, err := store.ListMCPBackends(t.Context(), ResourceListParams{Namespace: "team-a", PageSize: 50, PageNum: 1})
	if !errors.Is(err, wantErr) {
		t.Errorf("ListMCPBackends(page failure) error = %v, want wrapped %v", err, wantErr)
	}

	if diff := cmp.Diff(MCPBackendPage{}, got); diff != "" {
		t.Errorf("ListMCPBackends(page failure) returned partial page (-want +got):\n%s", diff)
	}
}

func TestListMCPBackendsNoMatch(t *testing.T) {
	store, mock := newResourceTestStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `mcpbackends` WHERE namespace = ? AND display_name LIKE ? ESCAPE '!'")).
		WithArgs("team-a", "%missing%").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `mcpbackends` WHERE namespace = ? AND display_name LIKE ? ESCAPE '!' ORDER BY name LIMIT ?")).
		WithArgs("team-a", "%missing%", 50).WillReturnRows(sqlmock.NewRows([]string{"name"}))
	mock.ExpectCommit()
	got, err := store.ListMCPBackends(t.Context(), ResourceListParams{Namespace: "team-a", PageSize: 50, PageNum: 1, DisplayName: "missing"})
	if err != nil {
		t.Fatalf("ListMCPBackends(no match) error = %v, want nil", err)
	}

	if len(got.Items) != 0 || got.TotalCount != 0 {
		t.Errorf("ListMCPBackends(no match) = %+v, want empty page and total 0", got)
	}
}
