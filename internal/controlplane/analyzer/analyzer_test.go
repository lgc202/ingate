package analyzer

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestNormalizePathAndLoginDetection(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"/api/v1/users/42/orders/550e8400-e29b-41d4-a716-446655440000?page=1", "/api/v1/users/{id}/orders/{uuid}"},
		{"/profiles/alice@example.com/tokens/deadbeefcafebabe0123456789abcdef", "/profiles/{email}/tokens/{token}"},
		{"/api/v1/auth/login", "/api/v1/auth/login"},
		{"", "/"},
	}

	for _, tc := range cases {
		if got := NormalizePath(tc.raw); got != tc.want {
			t.Errorf("NormalizePath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	suspected, draft := DetectSuspectedLogin("app.example.com", "POST", "/api/v1/auth/login")
	if !suspected || draft == "" {
		t.Fatalf("DetectSuspectedLogin(POST login) = (%v, %q), want suspected with draft", suspected, draft)
	}

	var rule resource.AccountRule
	if err := json.Unmarshal([]byte(draft), &rule); err != nil {
		t.Fatalf("unmarshal suggested rule: %v", err)
	}

	if rule.Host != "app.example.com" || rule.LoginPath != "/api/v1/auth/login" || rule.Enabled {
		t.Errorf("suggested rule = %+v, want disabled draft for app.example.com", rule)
	}

	if got, _ := DetectSuspectedLogin("app.example.com", "GET", "/api/v1/auth/login"); got {
		t.Error("GET /api/v1/auth/login must not be flagged as suspected login")
	}

	if got, _ := DetectSuspectedLogin("app.example.com", "POST", "/api/v1/orders"); got {
		t.Error("POST /api/v1/orders must not be flagged as suspected login")
	}
}

func TestAnalyzerBoundedLRUAndDeltaFlush(t *testing.T) {
	var flushedAssets []APIAsset
	var flushedProfiles []AccountProfile

	a := New(Options{
		MaxPathSlots: 3,
		OnFlush: func(_ context.Context, assets []APIAsset, profiles []AccountProfile) error {
			flushedAssets = append(flushedAssets, assets...)
			flushedProfiles = append(flushedProfiles, profiles...)

			return nil
		},
	})

	now := time.Now().UTC()
	batch1 := []Event{
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/a/1", StatusCode: 200, Principal: "alice", OccurredAt: now},
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/a/2", StatusCode: 500, Principal: "alice", OccurredAt: now},
		{Namespace: "prod", Host: "api.local", Method: "POST", Path: "/v1/login", StatusCode: 200, Principal: "bob", OccurredAt: now},
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/b", StatusCode: 200, OccurredAt: now},
		// 再次命中 /a/{id} 刷新其 LRU 热度，随后插入 /c 与 /d 淘汰更早的长尾路径 /b 与 /v1/login。
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/a/3", StatusCode: 200, OccurredAt: now},
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/c", StatusCode: 200, OccurredAt: now},
		{Namespace: "prod", Host: "api.local", Method: "GET", Path: "/d", StatusCode: 200, OccurredAt: now},
	}

	if err := a.ProcessBatch(context.Background(), batch1); err != nil {
		t.Fatalf("ProcessBatch(batch1) error = %v", err)
	}

	stats := a.SnapshotStats()
	if stats.ActivePathSlots != 3 {
		t.Errorf("ActivePathSlots = %d, want 3", stats.ActivePathSlots)
	}

	if stats.EvictedPaths != 2 {
		t.Errorf("EvictedPaths = %d, want 2", stats.EvictedPaths)
	}

	var alice AccountProfile
	for _, p := range flushedProfiles {
		if p.Principal == "alice" {
			alice = p
		}
	}

	if alice.TotalRequests != 2 || alice.ErrorRequests != 1 {
		t.Errorf("alice profile = %+v, want total=2 errors=1", alice)
	}

	// 二次空刷新不得重复吐出已落盘增量。
	beforeCount := len(flushedAssets)
	if err := a.Flush(context.Background()); err != nil {
		t.Fatalf("Flush(empty) error = %v", err)
	}

	if len(flushedAssets) != beforeCount {
		t.Errorf("second flush emitted %d extra assets, want 0", len(flushedAssets)-beforeCount)
	}
}

func TestClickHouseSourceAdvancesCursor(t *testing.T) {
	t0 := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	var seenQueries []accesslog.Query

	src := NewClickHouseSource("default", []string{"prod"}, func(_ context.Context, q accesslog.Query) ([]accesslog.Record, error) {
		seenQueries = append(seenQueries, q)
		if len(seenQueries) == 1 {
			return []accesslog.Record{
				{
					Entry: accesslog.Entry{
						StartTime:  t0,
						Method:     "POST",
						Path:       "/api/login",
						RouteName:  "portal.example.com",
						StatusCode: 200,
					},
					Model: &accesslog.Model{ConsumerName: "alice"},
				},
			}, nil
		}

		return nil, nil
	})

	events, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch(1) error = %v", err)
	}

	if len(events) != 1 || events[0].Principal != "alice" {
		t.Fatalf("Fetch(1) events = %+v, want 1 event for alice", events)
	}

	if _, err := src.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch(2) error = %v", err)
	}

	if len(seenQueries) != 2 || !seenQueries[1].StartTime.Equal(t0.Add(time.Millisecond)) {
		t.Errorf("second query StartTime = %v, want %v", seenQueries[1].StartTime, t0.Add(time.Millisecond))
	}
}
