package ratelimit

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/aiproxy/xds"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

type fakePolicyService struct {
	calls       []*policyv1.CheckLimitsRequest
	recordCalls []*policyv1.RecordTokensRequest
	reply       *policyv1.CheckLimitsReply
	err         error
	recordErr   error
}

func (f *fakePolicyService) CheckLimits(_ context.Context, req *policyv1.CheckLimitsRequest, _ ...grpc.CallOption) (*policyv1.CheckLimitsReply, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}

	return f.reply, nil
}

func (f *fakePolicyService) RecordTokens(_ context.Context, req *policyv1.RecordTokensRequest, _ ...grpc.CallOption) (*policyv1.RecordTokensReply, error) {
	f.recordCalls = append(f.recordCalls, req)
	if f.recordErr != nil {
		return nil, f.recordErr
	}

	return &policyv1.RecordTokensReply{}, nil
}

func TestClientCheckSkipsRPCWhenNoRules(t *testing.T) {
	svc := &fakePolicyService{err: errors.New("must not be called")}
	client := NewClient(svc, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	decision := client.Check(t.Context(), ScopeModelRoute, xds.RateLimitContext{
		Namespace: "team-a",
		RouteName: "chat",
	})
	if !decision.Allowed || decision.Unavailable || decision.Err != nil {
		t.Fatalf("Check(no rules) = %+v, want Allowed", decision)
	}

	if len(svc.calls) != 0 {
		t.Errorf("Check(no rules) made %d RPC calls, want 0", len(svc.calls))
	}
}

func TestClientCheckCombinesRouteAndConsumerInSingleRPC(t *testing.T) {
	svc := &fakePolicyService{
		reply: &policyv1.CheckLimitsReply{
			Allowed:         false,
			DeniedScope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
			DeniedSubjectId: "uid-consumer-1",
			DeniedRule:      "consumer-rpm",
			RetryAfter:      durationpb.New(1200 * time.Millisecond),
		},
	}
	client := NewClient(svc, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	decision := client.Check(t.Context(), ScopeModelRoute, xds.RateLimitContext{
		Namespace: "team-a",
		RouteName: "chat",
		RouteLimit: &xds.RateLimit{
			FailClosed: false,
			Rules:      []xds.RateLimitRule{{Name: "route-rps", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowSecond, Limit: 10}},
		},
		ConsumerUID: "uid-consumer-1",
		ConsumerLimit: &xds.RateLimit{
			FailClosed: true,
			Rules:      []xds.RateLimitRule{{Name: "consumer-rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 60}},
		},
	})
	if decision.Allowed || decision.Unavailable || decision.Err != nil {
		t.Fatalf("Check(denied) = %+v, want denied decision", decision)
	}

	if decision.DeniedRule != "consumer-rpm" || decision.DeniedScope != policyv1.LimitScope_LIMIT_SCOPE_CONSUMER || decision.RetryAfter != 1200*time.Millisecond {
		t.Errorf("Check(denied) details = %+v, want consumer-rpm / CONSUMER / 1.2s", decision)
	}

	if len(svc.calls) != 1 {
		t.Fatalf("Check(combined) RPC calls = %d, want 1", len(svc.calls))
	}

	wantReq := &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{
			{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
				Namespace: "team-a",
				SubjectId: "chat",
				Rules: []*policyv1.LimitRule{
					{Name: "route-rps", Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS, Window: policyv1.LimitWindow_LIMIT_WINDOW_SECOND, Limit: 10, Hits: 1},
				},
			},
			{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
				Namespace: "team-a",
				SubjectId: "uid-consumer-1",
				Rules: []*policyv1.LimitRule{
					{Name: "consumer-rpm", Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS, Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 60, Hits: 1},
				},
			},
		},
	}
	if diff := cmp.Diff(wantReq, svc.calls[0], protocmp.Transform()); diff != "" {
		t.Errorf("CheckLimitsRequest mismatch (-want +got):\n%s", diff)
	}
}

func TestClientCheckCombinedFailureModePrefersFailClosed(t *testing.T) {
	svc := &fakePolicyService{err: status.Error(codes.Unavailable, "redis down")}
	client := NewClient(svc, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	// 路由 FailOpen + Consumer FailClosed：任一生效主体要求 FailClosed 时必须返回 Unavailable。
	decision := client.Check(t.Context(), ScopeMCPRoute, xds.RateLimitContext{
		Namespace: "team-a",
		RouteName: "tools",
		RouteLimit: &xds.RateLimit{
			FailClosed: false,
			Rules:      []xds.RateLimitRule{{Name: "route-rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 60}},
		},
		ConsumerUID: "uid-consumer-1",
		ConsumerLimit: &xds.RateLimit{
			FailClosed: true,
			Rules:      []xds.RateLimitRule{{Name: "consumer-rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 30}},
		},
	})
	if decision.Allowed || !decision.Unavailable {
		t.Errorf("Check(mixed failure modes on error) = %+v, want Unavailable", decision)
	}

	// 双方均 FailOpen 时故障降级放行。
	openDecision := client.Check(t.Context(), ScopeMCPRoute, xds.RateLimitContext{
		Namespace: "team-a",
		RouteName: "tools",
		RouteLimit: &xds.RateLimit{
			FailClosed: false,
			Rules:      []xds.RateLimitRule{{Name: "route-rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 60}},
		},
		ConsumerUID: "uid-consumer-1",
		ConsumerLimit: &xds.RateLimit{
			FailClosed: false,
			Rules:      []xds.RateLimitRule{{Name: "consumer-rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 30}},
		},
	})
	if !openDecision.Allowed || openDecision.Unavailable {
		t.Errorf("Check(both fail open on error) = %+v, want Allowed", openDecision)
	}
}

func TestClientCheckPreservesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	svc := &fakePolicyService{err: context.Canceled}
	client := NewClient(svc, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	decision := client.Check(ctx, ScopeModelRoute, xds.RateLimitContext{
		Namespace: "team-a",
		RouteName: "chat",
		RouteLimit: &xds.RateLimit{
			FailClosed: true,
			Rules:      []xds.RateLimitRule{{Name: "rpm", Metric: xds.RateLimitMetricRequests, Window: xds.RateLimitWindowMinute, Limit: 60}},
		},
	})
	if !errors.Is(decision.Err, context.Canceled) {
		t.Errorf("Check(canceled ctx) Err = %v, want context.Canceled", decision.Err)
	}
}

func TestRetryAfterHeader(t *testing.T) {
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{
		{d: -time.Second, want: ""},
		{d: 0, want: ""},
		{d: time.Nanosecond, want: "1"},
		{d: time.Second, want: "1"},
		{d: time.Second + time.Millisecond, want: "2"},
		{d: 60 * time.Second, want: "60"},
	} {
		if got := RetryAfterHeader(tt.d); got != tt.want {
			t.Errorf("RetryAfterHeader(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestClientTokenRulesFilteredOnMCPAndRecordedOnModel(t *testing.T) {
	svc := &fakePolicyService{reply: &policyv1.CheckLimitsReply{Allowed: true}}
	client := NewClient(svc, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	consumerTokenOnly := &xds.RateLimit{
		FailClosed: true,
		Rules: []xds.RateLimitRule{
			{Name: "tpm", Metric: xds.RateLimitMetricTokens, Window: xds.RateLimitWindowMinute, Limit: 1000},
			{Name: "tpd", Metric: xds.RateLimitMetricTokens, Window: xds.RateLimitWindowDay, Limit: 10000},
		},
	}

	// MCP 路由不执行 Consumer 的 Token 规则；没有请求规则时零 RPC。
	target := xds.RateLimitContext{
		Namespace:     "team-a",
		RouteName:     "tools",
		ConsumerUID:   "uid-1",
		ConsumerLimit: consumerTokenOnly,
	}
	mcpDecision := client.Check(t.Context(), ScopeMCPRoute, target)
	if !mcpDecision.Allowed || len(svc.calls) != 0 {
		t.Fatalf("Check(MCP with token-only consumer) = (%+v, calls=%d), want Allowed with 0 RPC", mcpDecision, len(svc.calls))
	}

	admitted := time.Date(2026, 12, 14, 10, 30, 0, 0, time.UTC)
	target.RouteName = "chat"
	client.RecordTokens(t.Context(), "evt-123", admitted, 42, target)
	if len(svc.recordCalls) != 1 {
		t.Fatalf("RecordTokens calls = %d, want 1", len(svc.recordCalls))
	}

	got := svc.recordCalls[0]
	if got.EventId != "evt-123" || got.Tokens != 42 || !got.AdmittedAt.AsTime().Equal(admitted) || len(got.Targets) != 1 || len(got.Targets[0].Rules) != 2 {
		t.Errorf("RecordTokensRequest = %+v, want evt-123 / 42 / 2 token rules", got)
	}
}
