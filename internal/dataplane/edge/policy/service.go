// Package policy 实现数据面边缘节点的两阶段原子限流与 Token 预扣/结算 gRPC 服务。
package policy

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

// SnapshotReader 提供无锁只读 EdgeSnapshot 访问，用于实时读取 ModelPricing 与 BudgetPolicy。
type SnapshotReader interface {
	Snapshot() (*snapshot.Snapshot, bool)
}

// Option 配置策略服务的可选协作者。
type Option func(*Service)

// WithSnapshots 注入 EdgeSnapshot 读取器以启用热路径 FinOps 月度预算校验与定点扣费。
func WithSnapshots(reader SnapshotReader) Option {
	return func(s *Service) {
		s.snapshots = reader
	}
}

// Service 实现 policy.v1.RateLimitService，由 edge-sync.sock 与本地 extproc 共享调用。
type Service struct {
	policyv1.UnimplementedRateLimitServiceServer

	limiter   ratelimit.Limiter
	snapshots SnapshotReader
	budgets   *BudgetTracker
	degraded  atomic.Bool
}

var _ policyv1.RateLimitServiceServer = (*Service)(nil)

// NewService 构造边缘策略限流与 FinOps 预算服务。
func NewService(limiter ratelimit.Limiter, opts ...Option) (*Service, error) {
	if limiter == nil {
		return nil, errors.New("policy rate limiter is required")
	}

	s := &Service{
		limiter: limiter,
		budgets: NewBudgetTracker(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	return s, nil
}

// BudgetTracker 返回当前边缘节点挂载的 FinOps 月度预算账本追踪器。
func (s *Service) BudgetTracker() *BudgetTracker {
	return s.budgets
}

// Degraded 返回最近一次限流判定是否处于主存储故障降级态，供心跳上报控制面。
func (s *Service) Degraded() bool {
	return s.degraded.Load()
}

// CheckLimits 按声明顺序对一个或多个限流主体执行 RPM + TPM 原子准入、可选 Token 预扣与 FinOps 预算预检。
func (s *Service) CheckLimits(ctx context.Context, req *policyv1.CheckLimitsRequest) (*policyv1.CheckLimitsReply, error) {
	if req == nil || (len(req.GetTargets()) == 0 && req.GetConsumerName() == "") {
		return nil, status.Error(codes.InvalidArgument, "at least one limit target or consumer_name is required")
	}

	now := time.Now().UTC()
	if s.snapshots != nil && req.GetConsumerName() != "" {
		if snap, ok := s.snapshots.Snapshot(); ok {
			ns := req.GetNamespace()
			if ns == "" && len(req.GetTargets()) > 0 {
				ns = req.GetTargets()[0].GetNamespace()
			}

			if budgetPol, found := snap.LookupBudgetPolicy(ns, req.GetConsumerName()); found {
				if bd := s.budgets.CheckBudget(ns, req.GetConsumerName(), budgetPol, now); !bd.Allowed {
					return &policyv1.CheckLimitsReply{
						Allowed:         false,
						DeniedScope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
						DeniedSubjectId: req.GetConsumerName(),
						DeniedRule:      "budget:" + budgetPol.Name,
						AdmittedAt:      timestamppb.New(now),
					}, nil
				}
			}
		}
	}

	var (
		admittedAt  time.Time
		totalRes    int64
		anyDegraded bool
	)

	leaseTTL := req.GetLeaseTtl().AsDuration()

	for i, target := range req.GetTargets() {
		reqRules, tokRules, hits, err := convertRules(target.GetRules())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "target %d: %v", i, err)
		}

		// 仅在存在 Token 规则的主体上执行预扣租约。
		var reserve int64
		if len(tokRules) > 0 && req.GetTokenReserve() > 0 {
			reserve = req.GetTokenReserve()
		}

		decision, err := s.limiter.Allow(ctx, ratelimit.CheckRequest{
			Subject:      subjectKey(target.GetScope(), target.GetNamespace(), target.GetSubjectId()),
			Rules:        reqRules,
			Hits:         hits,
			TokenRules:   tokRules,
			TokenReserve: reserve,
			LeaseID:      req.GetLeaseId(),
			LeaseTTL:     leaseTTL,
		})
		if err != nil {
			return nil, status.Errorf(codes.Unavailable, "rate limit backend unavailable: %v", err)
		}

		if decision.Degraded {
			anyDegraded = true
		}

		if admittedAt.IsZero() && !decision.AdmittedAt.IsZero() {
			admittedAt = decision.AdmittedAt
		}

		if !decision.Allowed {
			s.degraded.Store(anyDegraded)

			return &policyv1.CheckLimitsReply{
				Allowed:         false,
				RetryAfter:      durationpb.New(decision.RetryAfter),
				DeniedScope:     target.GetScope(),
				DeniedSubjectId: target.GetSubjectId(),
				DeniedRule:      decision.FailedRule,
				AdmittedAt:      timestamppb.New(admittedAt),
				Degraded:        anyDegraded,
			}, nil
		}

		if decision.Reserved > totalRes {
			totalRes = decision.Reserved
		}
	}

	s.degraded.Store(anyDegraded)
	if admittedAt.IsZero() {
		admittedAt = time.Now().UTC()
	}

	return &policyv1.CheckLimitsReply{
		Allowed:        true,
		AdmittedAt:     timestamppb.New(admittedAt),
		ReservedTokens: totalRes,
		Degraded:       anyDegraded,
	}, nil
}

// RecordTokens 按准入时间与 event_id 对已预扣 Token 配额执行幂等多退少补结算，并同步扣减 FinOps 预算账本。
func (s *Service) RecordTokens(ctx context.Context, req *policyv1.RecordTokensRequest) (*policyv1.RecordTokensReply, error) {
	hasBilling := req != nil && req.GetConsumerName() != "" && req.GetModel() != ""
	if req == nil || req.GetEventId() == "" || (len(req.GetTargets()) == 0 && !hasBilling) {
		return nil, status.Error(codes.InvalidArgument, "event_id and targets or billing context are required")
	}

	if !req.GetAdmittedAt().IsValid() {
		return nil, status.Error(codes.InvalidArgument, "valid admitted_at is required")
	}

	admittedAt := req.GetAdmittedAt().AsTime().UTC()

	for i, target := range req.GetTargets() {
		rules := make([]ratelimit.Rule, 0, len(target.GetRules()))
		for _, r := range target.GetRules() {
			win, err := convertWindow(r.GetWindow())
			if err != nil {
				return nil, status.Errorf(codes.InvalidArgument, "target %d rule %q: %v", i, r.GetName(), err)
			}

			rules = append(rules, ratelimit.Rule{Name: r.GetName(), Window: win})
		}

		if err := s.limiter.Reconcile(ctx, ratelimit.ReconcileRequest{
			Subject:        subjectKey(target.GetScope(), target.GetNamespace(), target.GetSubjectId()),
			EventID:        req.GetEventId(),
			AdmittedAt:     admittedAt,
			TokenRules:     rules,
			ActualTokens:   req.GetTokens(),
			ReservedTokens: req.GetReservedTokens(),
		}); err != nil {
			return nil, status.Errorf(codes.Unavailable, "reconcile tokens failed: %v", err)
		}
	}

	if hasBilling && s.snapshots != nil {
		if snap, ok := s.snapshots.Snapshot(); ok {
			ns := req.GetNamespace()
			if ns == "" && len(req.GetTargets()) > 0 {
				ns = req.GetTargets()[0].GetNamespace()
			}

			if pricing, found := snap.LookupModelPricing(ns, req.GetProvider(), req.GetModel()); found {
				s.budgets.RecordUsage(ns, req.GetConsumerName(), pricing, req.GetInputTokens(), req.GetCachedInputTokens(), req.GetOutputTokens(), admittedAt)
			}
		}
	}

	return &policyv1.RecordTokensReply{}, nil
}

func subjectKey(scope policyv1.LimitScope, namespace, subjectID string) string {
	var scopeName string
	switch scope {
	case policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE:
		scopeName = "model_route"
	case policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE:
		scopeName = "mcp_route"
	case policyv1.LimitScope_LIMIT_SCOPE_CONSUMER:
		scopeName = "consumer"
	case policyv1.LimitScope_LIMIT_SCOPE_HTTP_ROUTE:
		scopeName = "http_route"
	default:
		scopeName = "unknown"
	}

	return scopeName + ":" + namespace + ":" + subjectID
}

func convertRules(in []*policyv1.LimitRule) ([]ratelimit.Rule, []ratelimit.Rule, int64, error) {
	var (
		reqRules []ratelimit.Rule
		tokRules []ratelimit.Rule
		hits     int64
	)

	for _, r := range in {
		win, err := convertWindow(r.GetWindow())
		if err != nil {
			return nil, nil, 0, fmt.Errorf("rule %q: %w", r.GetName(), err)
		}

		rule := ratelimit.Rule{
			Name:   r.GetName(),
			Window: win,
			Limit:  r.GetLimit(),
		}

		if r.GetMetric() == policyv1.LimitMetric_LIMIT_METRIC_TOKENS {
			tokRules = append(tokRules, rule)
			continue
		}

		reqRules = append(reqRules, rule)
		if r.GetHits() > hits {
			hits = r.GetHits()
		}
	}

	if hits == 0 && len(reqRules) > 0 {
		hits = 1
	}

	return reqRules, tokRules, hits, nil
}

func convertWindow(w policyv1.LimitWindow) (ratelimit.Window, error) {
	switch w {
	case policyv1.LimitWindow_LIMIT_WINDOW_SECOND:
		return ratelimit.WindowSecond, nil
	case policyv1.LimitWindow_LIMIT_WINDOW_MINUTE:
		return ratelimit.WindowMinute, nil
	case policyv1.LimitWindow_LIMIT_WINDOW_DAY:
		return ratelimit.WindowDay, nil
	default:
		return "", fmt.Errorf("unsupported limit window %v", w)
	}
}
