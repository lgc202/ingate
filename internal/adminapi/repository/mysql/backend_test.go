package mysql

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/go-cmp/cmp"
)

func TestUpsertBackendTLSReplacesAndClears(t *testing.T) {
	for _, tt := range []struct {
		name  string
		tls   *BackendTLSSettings
		value any
	}{
		{
			name:  "enable",
			tls:   &BackendTLSSettings{SNI: "service.example.com", WellKnownCACertificates: "System"},
			value: `{"sni":"service.example.com","wellKnownCACertificates":"System"}`,
		},
		{name: "clear", value: nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, mock := newResourceTestStore(t)
			backend := Backend{
				Namespace: "team-a",
				Name:      "service",
				Version:   "9",
				TLS:       tt.tls,
				CreatedAt: time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC),
			}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT `id` FROM `backends`").WithArgs("team-a", "service", 1).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(41))
			mock.ExpectExec(regexp.QuoteMeta("UPDATE `backends` SET `display_name`=?,`tls`=?,`version`=?,`created_at`=?,`updated_at`=? WHERE `id` = ?")).
				WithArgs("", tt.value, "9", backend.CreatedAt, sqlmock.AnyArg(), 41).
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("DELETE FROM `backend_endpoints`").WithArgs(41).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()

			if err := store.UpsertBackend(t.Context(), backend); err != nil {
				t.Errorf("UpsertBackend(TLS=%+v) error = %v, want nil", tt.tls, err)
			}
		})
	}
}

func TestGetBackendsByNamesDeduplicatesAndLoadsEndpoints(t *testing.T) {
	store, mock := newResourceTestStore(t)
	recordReadOnlyTransaction(t, store)

	empty, err := store.GetBackendsByNames(t.Context(), "team-a", []string{"", ""})
	if err != nil || len(empty) != 0 {
		t.Fatalf("GetBackendsByNames(empty) = (%+v, %v), want empty map without query", empty, err)
	}

	createdAt := time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backends` WHERE namespace = ? AND name IN (?,?) ORDER BY name")).
		WithArgs("team-a", "alpha", "missing").
		WillReturnRows(sqlmock.NewRows([]string{"id", "namespace", "name", "display_name", "tls", "version", "created_at"}).
			AddRow(7, "team-a", "alpha", "DeepSeek", `{"sni":"api.deepseek.com","wellKnownCACertificates":"System"}`, "3", createdAt))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backend_endpoints` WHERE backend_id IN (?) ORDER BY backend_id, address, port")).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"id", "backend_id", "address", "port", "weight"}).
			AddRow(1, 7, "api.deepseek.com", 443, 1))
	mock.ExpectCommit()

	got, err := store.GetBackendsByNames(t.Context(), "team-a", []string{"missing", "alpha", "alpha"})
	if err != nil {
		t.Fatalf("GetBackendsByNames(batch) error = %v, want nil", err)
	}

	want := map[string]Backend{
		"alpha": {
			ID:          7,
			Namespace:   "team-a",
			Name:        "alpha",
			DisplayName: "DeepSeek",
			TLS:         &BackendTLSSettings{SNI: "api.deepseek.com", WellKnownCACertificates: "System"},
			Version:     "3",
			CreatedAt:   createdAt,
			Endpoints:   []BackendEndpoint{{ID: 1, BackendID: 7, Address: "api.deepseek.com", Port: 443, Weight: 1}},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GetBackendsByNames(batch) mismatch (-want +got):\n%s", diff)
	}
}
