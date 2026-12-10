package mysql

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/go-cmp/cmp"
)

func TestListHTTPRoutesPreservesJSONOrder(t *testing.T) {
	store, mock := newResourceTestStore(t)
	recordReadOnlyTransaction(t, store)
	want := HTTPRoutePage{
		TotalCount: 2,
		Items: []HTTPRoute{
			{
				ID:          1,
				Namespace:   "team-a",
				Name:        "first",
				DisplayName: "订单路由",
				RateLimit: &HTTPRouteRateLimit{
					FailureMode: "FailClosed",
					Rules: []HTTPRouteRateLimitRule{
						{Name: "minute", Metric: "Requests", Window: "Minute", Limit: 600},
						{Name: "second", Metric: "Requests", Window: "Second", Limit: 20},
					},
				},
				Parents: []HTTPRouteParent{
					{Name: "edge", SectionName: "z"},
					{Name: "edge", SectionName: "a"},
				},
				Rules: []HTTPRouteRule{
					{
						Name: "z-rule",
						Matches: []HTTPRouteMatch{
							{PathType: "Exact", PathValue: "/z"},
							{PathType: "Exact", PathValue: "/a"},
						},
						BackendRefs: []HTTPRouteBackendRef{{Name: "z-backend"}},
					},
					{
						Name:        "a-rule",
						Matches:     []HTTPRouteMatch{{PathType: "PathPrefix", PathValue: "/"}},
						BackendRefs: []HTTPRouteBackendRef{{Name: "a-backend"}},
					},
				},
			},
			{
				ID:          2,
				Namespace:   "team-a",
				Name:        "second",
				DisplayName: "另一个路由",
				Parents:     []HTTPRouteParent{{Name: "other", SectionName: "http"}},
				Rules: []HTTPRouteRule{
					{
						Name:        "second-rule",
						Matches:     []HTTPRouteMatch{{PathType: "Exact", PathValue: "/second"}},
						BackendRefs: []HTTPRouteBackendRef{{Name: "second-backend"}},
					},
				},
			},
		},
	}

	route := want.Items[0]
	second := want.Items[1]
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `httproutes` WHERE namespace = \\?").WithArgs("team-a").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery("FROM `httproutes` WHERE namespace = \\? ORDER BY name LIMIT").WithArgs("team-a", 20).
		WillReturnRows(sqlmock.NewRows([]string{"namespace", "id", "name", "display_name", "parents", "rules", "rate_limit"}).
			AddRow("team-a", route.ID, route.Name, route.DisplayName, projectionJSON(t, route.Parents), projectionJSON(t, route.Rules), projectionJSON(t, route.RateLimit)).
			AddRow("team-a", second.ID, second.Name, second.DisplayName, projectionJSON(t, second.Parents), projectionJSON(t, second.Rules), nil))
	mock.ExpectCommit()

	got, err := store.ListHTTPRoutes(t.Context(), HTTPRouteListParams{Namespace: "team-a", PageSize: 20, PageNum: 1})
	if err != nil {
		t.Fatalf("ListHTTPRoutes(page 1) error = %v, want nil", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ListHTTPRoutes(page 1) mismatch (-want +got):\n%s", diff)
	}
}

func TestGetHTTPRouteRejectsInvalidJSONWithoutPartialState(t *testing.T) {
	store, mock := newResourceTestStore(t)
	mock.ExpectQuery("FROM `httproutes` WHERE namespace = \\? AND name =").WithArgs("team-a", "broken", 1).
		WillReturnRows(sqlmock.NewRows([]string{"namespace", "id", "name", "parents", "rules", "rate_limit"}).
			AddRow("team-a", 1, "broken", `[{"name":"edge"}]`, `[]`, `{"rules":`))

	got, err := store.GetHTTPRoute(t.Context(), "team-a", "broken")
	if err == nil {
		t.Fatal("GetHTTPRoute(broken) error = nil, want JSON decoding error")
	}

	if diff := cmp.Diff(HTTPRoute{}, got); diff != "" {
		t.Errorf("GetHTTPRoute(broken) returned partial state (-want +got):\n%s", diff)
	}
}

func TestUpsertHTTPRouteReplacesAndClearsRateLimit(t *testing.T) {
	store, mock := newResourceTestStore(t)
	route := HTTPRoute{
		Namespace: "team-a",
		Name:      "edge",
		Version:   "9",
		CreatedAt: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC),
		Parents:   []HTTPRouteParent{{Name: "gateway", SectionName: "http"}},
		Rules: []HTTPRouteRule{
			{
				Matches:     []HTTPRouteMatch{{PathType: "PathPrefix", PathValue: "/"}},
				BackendRefs: []HTTPRouteBackendRef{{Name: "backend"}},
			},
		},
	}

	limit := &HTTPRouteRateLimit{
		FailureMode: "FailOpen",
		Rules:       []HTTPRouteRateLimitRule{{Name: "burst", Metric: "Requests", Window: "Second", Limit: 20}},
	}

	for _, tt := range []struct {
		name     string
		limit    *HTTPRouteRateLimit
		sqlValue driver.Value
	}{
		{name: "set", limit: limit, sqlValue: projectionJSON(t, limit)},
		{name: "clear"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route.RateLimit = tt.limit
			mock.ExpectBegin()
			mock.ExpectExec(projectionUpsertSQL("httproutes", "display_name", "version", "created_at", "parents", "rules", "rate_limit")).
				WithArgs("team-a", "edge", "", "9", route.CreatedAt, sqlmock.AnyArg(), projectionJSON(t, route.Parents), projectionJSON(t, route.Rules), tt.sqlValue).
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()

			if err := store.UpsertHTTPRoute(t.Context(), route); err != nil {
				t.Errorf("UpsertHTTPRoute(edge) error = %v", err)
			}
		})
	}
}

func TestUpsertHTTPRouteRollsBackWriteFailure(t *testing.T) {
	store, mock := newResourceTestStore(t)
	wantErr := errors.New("projection write failed")
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `httproutes`.*ON DUPLICATE KEY UPDATE").WillReturnError(wantErr)
	mock.ExpectRollback()

	err := store.UpsertHTTPRoute(t.Context(), HTTPRoute{Namespace: "team-a", Name: "edge"})
	if !errors.Is(err, wantErr) {
		t.Errorf("UpsertHTTPRoute(edge) error = %v, want wrapped %v", err, wantErr)
	}
}

func TestListHTTPRoutesCombinesLiteralNameGatewayAndBackendFilters(t *testing.T) {
	store, mock := newResourceTestStore(t)
	condition := "display_name LIKE ? ESCAPE '!' AND JSON_CONTAINS(parents, JSON_OBJECT('name', ?)) AND JSON_CONTAINS(rules, JSON_OBJECT('backendRefs', JSON_ARRAY(JSON_OBJECT('name', ?))))"
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `httproutes` WHERE namespace = ? AND "+condition)).
		WithArgs("team-a", "%订单!%!_!!%", "edge", "orders-svc").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `httproutes` WHERE namespace = ? AND "+condition+" ORDER BY name LIMIT ?")).
		WithArgs("team-a", "%订单!%!_!!%", "edge", "orders-svc", 20).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
	mock.ExpectCommit()

	got, err := store.ListHTTPRoutes(t.Context(), HTTPRouteListParams{
		Namespace:   "team-a",
		PageSize:    20,
		PageNum:     1,
		DisplayName: "订单%_!",
		GatewayName: "edge",
		BackendName: "orders-svc",
	})
	if err != nil {
		t.Fatalf("ListHTTPRoutes(filtered) error = %v, want nil", err)
	}

	if len(got.Items) != 0 || got.TotalCount != 0 {
		t.Errorf("ListHTTPRoutes(no match) = %+v, want empty page and total 0", got)
	}
}

func projectionJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal(%T) error = %v, want nil", value, err)
	}

	return string(data)
}
