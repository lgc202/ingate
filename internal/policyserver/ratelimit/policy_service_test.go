package ratelimit

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

func TestCheckServiceAllowsAndAttributesFirstDeniedTarget(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	service := NewPolicyService(client, slog.New(slog.DiscardHandler), 4)
	req := &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{
			{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
				Namespace: "team-a",
				SubjectId: "chat-route",
				Rules: []*policyv1.LimitRule{
					{Name: "route-rpm", Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 2, Hits: 1},
				},
			},
			{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
				Namespace: "team-a",
				SubjectId: "uid-consumer-1",
				Rules: []*policyv1.LimitRule{
					{Name: "consumer-rps", Window: policyv1.LimitWindow_LIMIT_WINDOW_SECOND, Limit: 1, Hits: 1},
				},
			},
		},
	}

	first, err := service.CheckLimits(t.Context(), req)
	if err != nil || !first.GetAllowed() {
		t.Fatalf("first CheckLimits() = %v, %v, want allowed", first, err)
	}

	second, err := service.CheckLimits(t.Context(), req)
	if err != nil {
		t.Fatalf("second CheckLimits() error = %v", err)
	}

	if second.GetAllowed() ||
		second.GetDeniedScope() != policyv1.LimitScope_LIMIT_SCOPE_CONSUMER ||
		second.GetDeniedSubjectId() != "uid-consumer-1" ||
		second.GetDeniedRule() != "consumer-rps" ||
		second.GetRetryAfter().AsDuration() <= 0 {
		t.Fatalf("second CheckLimits() = %+v, want consumer-rps denied with positive retry_after", second)
	}

	third, err := service.CheckLimits(t.Context(), req)
	if err != nil {
		t.Fatalf("third CheckLimits() error = %v", err)
	}

	// 路由和调用方均超限时，优先归因排在前面的路由规则。
	if third.GetAllowed() ||
		third.GetDeniedScope() != policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE ||
		third.GetDeniedSubjectId() != "chat-route" ||
		third.GetDeniedRule() != "route-rpm" {
		t.Fatalf("third CheckLimits() = %+v, want route-rpm attributed first", third)
	}
}

func TestCheckServiceRejectsInvalidRequestsBeforeTouchingRedis(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	service := NewPolicyService(client, slog.New(slog.DiscardHandler), 2)
	validTarget := &policyv1.LimitTarget{
		Scope:     policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE,
		Namespace: "team-a",
		SubjectId: "tools",
		Rules: []*policyv1.LimitRule{
			{Name: "rps", Window: policyv1.LimitWindow_LIMIT_WINDOW_SECOND, Limit: 5, Hits: 1},
		},
	}

	tests := []struct {
		name string
		req  *policyv1.CheckLimitsRequest
	}{
		{name: "empty targets", req: &policyv1.CheckLimitsRequest{}},
		{
			name: "duplicate target subject",
			req:  &policyv1.CheckLimitsRequest{Targets: []*policyv1.LimitTarget{validTarget, validTarget}},
		},
		{
			name: "unsupported scope",
			req: &policyv1.CheckLimitsRequest{
				Targets: []*policyv1.LimitTarget{
					{Scope: policyv1.LimitScope_LIMIT_SCOPE_UNSPECIFIED, Namespace: "team-a", SubjectId: "tools", Rules: validTarget.Rules},
				},
			},
		},
		{
			name: "invalid second target prevents write on first",
			req: &policyv1.CheckLimitsRequest{
				Targets: []*policyv1.LimitTarget{
					validTarget,
					{Scope: policyv1.LimitScope_LIMIT_SCOPE_CONSUMER, Namespace: "team-a", SubjectId: "bad:id", Rules: validTarget.Rules},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.CheckLimits(t.Context(), tt.req); status.Code(err) != codes.InvalidArgument {
				t.Errorf("CheckLimits(%s) code = %v, want InvalidArgument", tt.name, status.Code(err))
			}
		})
	}

	if keys := server.Keys(); len(keys) != 0 {
		t.Errorf("invalid CheckLimits requests wrote Redis keys %v, want none", keys)
	}
}

func TestCheckServiceReportsUnavailableAndConcurrencyLimit(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	service := NewPolicyService(client, slog.New(slog.DiscardHandler), 1)
	req := &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{{
			Scope:     policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE,
			Namespace: "team-a",
			SubjectId: "tools",
			Rules:     []*policyv1.LimitRule{{Name: "rps", Window: policyv1.LimitWindow_LIMIT_WINDOW_SECOND, Limit: 5, Hits: 1}},
		}},
	}

	service.active <- struct{}{}
	if _, err := service.CheckLimits(t.Context(), req); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("saturated CheckLimits() code = %v, want ResourceExhausted", status.Code(err))
	}

	<-service.active

	server.Close()
	if _, err := service.CheckLimits(context.Background(), req); status.Code(err) != codes.Unavailable {
		t.Errorf("Redis down CheckLimits() code = %v, want Unavailable", status.Code(err))
	}
}

func TestCheckServiceTokenQuotaCheckAndIdempotentRecord(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	service := NewPolicyService(client, slog.New(slog.DiscardHandler), 4)
	now := time.Date(2026, 12, 14, 23, 59, 40, 0, time.UTC)
	service.quota.now = func() time.Time { return now }

	checkReq := &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{
			{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
				Namespace: "team-a",
				SubjectId: "chat",
				Rules: []*policyv1.LimitRule{
					{Name: "rpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 10, Hits: 1},
					{Name: "tpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 100},
					{Name: "tpd", Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS, Window: policyv1.LimitWindow_LIMIT_WINDOW_DAY, Limit: 150},
				},
			},
		},
	}

	// 1. 初始准入放行并钉住准入时间。
	first, err := service.CheckLimits(t.Context(), checkReq)
	if err != nil || !first.GetAllowed() {
		t.Fatalf("first CheckLimits() = %v, %v, want allowed", first, err)
	}

	if !first.GetAdmittedAt().AsTime().Equal(now) {
		t.Fatalf("first AdmittedAt = %v, want %v", first.GetAdmittedAt().AsTime(), now)
	}

	// 2. 事后回写 100 tokens；重复同一 event_id 不应多扣。
	recordReq := &policyv1.RecordTokensRequest{
		EventId:    "evt-1",
		AdmittedAt: first.GetAdmittedAt(),
		Tokens:     100,
		Targets: []*policyv1.TokenTarget{{
			Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
			Namespace: "team-a",
			SubjectId: "chat",
			Rules: []*policyv1.TokenRule{
				{Name: "tpm", Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE},
				{Name: "tpd", Window: policyv1.LimitWindow_LIMIT_WINDOW_DAY},
			},
		}},
	}
	if _, err := service.RecordTokens(t.Context(), recordReq); err != nil {
		t.Fatalf("first RecordTokens() error = %v", err)
	}

	if _, err := service.RecordTokens(t.Context(), recordReq); err != nil {
		t.Fatalf("duplicate RecordTokens() error = %v", err)
	}

	// 3. 同一分钟内再次检查：tpm 已达 100，应拒绝并给出距离下分钟 20s 的 RetryAfter。
	second, err := service.CheckLimits(t.Context(), checkReq)
	if err != nil {
		t.Fatalf("second CheckLimits() error = %v", err)
	}

	if second.GetAllowed() || second.GetDeniedRule() != "tpm" || second.GetRetryAfter().AsDuration() != 20*time.Second {
		t.Fatalf("second CheckLimits() = %+v, want denied by tpm with retry_after=20s", second)
	}

	// 4. 跨午夜进入新一天（00:00:05）：前一天准入的长流若延迟回写，仍归属前一天，不影响新一天配额。
	now = time.Date(2026, 12, 15, 0, 0, 5, 0, time.UTC)
	lateRecord := &policyv1.RecordTokensRequest{
		EventId:    "evt-late-prev-day",
		AdmittedAt: timestamppb.New(time.Date(2026, 12, 14, 23, 59, 50, 0, time.UTC)),
		Tokens:     200,
		Targets:    recordReq.Targets,
	}
	if _, err := service.RecordTokens(t.Context(), lateRecord); err != nil {
		t.Fatalf("late cross-midnight RecordTokens() error = %v", err)
	}

	nextDayCheck, err := service.CheckLimits(t.Context(), checkReq)
	if err != nil || !nextDayCheck.GetAllowed() {
		t.Fatalf("next day CheckLimits() = %v, %v, want allowed", nextDayCheck, err)
	}

	// 5. 当日回写 150 tokens 后触发 tpd 拒绝，RetryAfter 指向次日 00:00 UTC。
	if _, err := service.RecordTokens(t.Context(), &policyv1.RecordTokensRequest{
		EventId:    "evt-day2",
		AdmittedAt: nextDayCheck.GetAdmittedAt(),
		Tokens:     150,
		Targets:    recordReq.Targets,
	}); err != nil {
		t.Fatalf("day2 RecordTokens() error = %v", err)
	}

	// 推进 2 分钟让 tpm 桶滚过，验证 tpd 仍然阻断。
	now = time.Date(2026, 12, 15, 0, 2, 0, 0, time.UTC)
	dayExhausted, err := service.CheckLimits(t.Context(), checkReq)
	if err != nil {
		t.Fatalf("dayExhausted CheckLimits() error = %v", err)
	}

	wantWait := 24*time.Hour - 2*time.Minute
	if dayExhausted.GetAllowed() || dayExhausted.GetDeniedRule() != "tpd" || dayExhausted.GetRetryAfter().AsDuration() != wantWait {
		t.Fatalf("dayExhausted CheckLimits() = %+v, want denied by tpd with retry_after=%v", dayExhausted, wantWait)
	}
}

func TestCheckServiceRejectsInvalidTokenRequests(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	service := NewPolicyService(client, slog.New(slog.DiscardHandler), 2)

	// MCP 路由不允许配置 Token 规则；Token 规则不支持 SECOND 窗口。
	for _, tt := range []struct {
		name string
		req  *policyv1.CheckLimitsRequest
	}{
		{
			name: "token quota on MCP route",
			req: &policyv1.CheckLimitsRequest{
				Targets: []*policyv1.LimitTarget{{
					Scope:     policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE,
					Namespace: "team-a",
					SubjectId: "tools",
					Rules:     []*policyv1.LimitRule{{Name: "tpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 100}},
				}},
			},
		},
		{
			name: "token quota with second window",
			req: &policyv1.CheckLimitsRequest{
				Targets: []*policyv1.LimitTarget{{
					Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
					Namespace: "team-a",
					SubjectId: "chat",
					Rules:     []*policyv1.LimitRule{{Name: "tps", Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS, Window: policyv1.LimitWindow_LIMIT_WINDOW_SECOND, Limit: 100}},
				}},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.CheckLimits(t.Context(), tt.req); status.Code(err) != codes.InvalidArgument {
				t.Errorf("CheckLimits(%s) code = %v, want InvalidArgument", tt.name, status.Code(err))
			}
		})
	}

	validTarget := &policyv1.TokenTarget{
		Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
		Namespace: "team-a",
		SubjectId: "chat",
		Rules:     []*policyv1.TokenRule{{Name: "tpm", Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE}},
	}
	for _, tt := range []struct {
		name string
		req  *policyv1.RecordTokensRequest
	}{
		{name: "missing event id", req: &policyv1.RecordTokensRequest{AdmittedAt: timestamppb.Now(), Tokens: 10, Targets: []*policyv1.TokenTarget{validTarget}}},
		{name: "missing admitted_at", req: &policyv1.RecordTokensRequest{EventId: "e1", Tokens: 10, Targets: []*policyv1.TokenTarget{validTarget}}},
		{name: "zero tokens", req: &policyv1.RecordTokensRequest{EventId: "e1", AdmittedAt: timestamppb.Now(), Tokens: 0, Targets: []*policyv1.TokenTarget{validTarget}}},
		{name: "empty targets", req: &policyv1.RecordTokensRequest{EventId: "e1", AdmittedAt: timestamppb.Now(), Tokens: 10}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.RecordTokens(t.Context(), tt.req); status.Code(err) != codes.InvalidArgument {
				t.Errorf("RecordTokens(%s) code = %v, want InvalidArgument", tt.name, status.Code(err))
			}
		})
	}
}
