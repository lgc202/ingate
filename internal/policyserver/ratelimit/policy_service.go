package ratelimit

import (
	"context"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

// PolicyService 实现内部 policy.v1.RateLimitService，为模型路由、MCP 路由与调用方执行请求限流和 Token 配额控制。
type PolicyService struct {
	policyv1.UnimplementedRateLimitServiceServer

	limiter *rateLimiter
	quota   *tokenQuota
	logger  *slog.Logger
	active  chan struct{}
}

// NewPolicyService 创建具有独立非阻塞并发预算的内部限流与配额判定服务。
func NewPolicyService(client redis.UniversalClient, logger *slog.Logger, maxConcurrent uint32) *PolicyService {
	return &PolicyService{
		limiter: newRateLimiter(client),
		quota:   newTokenQuota(client),
		logger:  logger,
		active:  make(chan struct{}, maxConcurrent),
	}
}

// CheckLimits 校验全部限流主体后，先只读检查 Token 配额，再执行 Redis GCRA 请求限流。
// 任意主体超限时返回拒绝，RetryAfter 取全部拒绝规则的最大等待时间，归因记录首条拒绝规则，并返回准入时间。
func (s *PolicyService) CheckLimits(ctx context.Context, req *policyv1.CheckLimitsRequest) (*policyv1.CheckLimitsReply, error) {
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		s.logger.WarnContext(ctx, "policy check concurrency limit reached")
		return nil, status.Error(codes.ResourceExhausted, "rate limit service is busy")
	}

	targets, err := parseCheckRequest(req)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid policy check request", "err", err)
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	now := s.quota.now().UTC()
	reply := &policyv1.CheckLimitsReply{
		Allowed:    true,
		AdmittedAt: timestamppb.New(now),
	}
	var retryAfter time.Duration

	// 1. 先只读检查全部 Token 配额，配额已用尽时不消耗请求限流计数。
	for _, target := range targets {
		if len(target.tokenRules) == 0 {
			continue
		}

		outcome, err := s.quota.checkTokens(ctx, target.subject, target.tokenRules, now)
		if err != nil {
			s.logger.ErrorContext(ctx, "policy token check Redis operation failed", "err", err,
				"scope", string(target.subject.scope), "namespace", target.subject.namespace, "subject_id", target.subject.id)

			return nil, status.Error(codes.Unavailable, "rate limit backend unavailable")
		}

		retryAfter = max(retryAfter, outcome.retryAfter)
		if reply.Allowed {
			for i, result := range outcome.results {
				if !result.allowed {
					reply.Allowed = false
					reply.DeniedScope = target.protoScope
					reply.DeniedSubjectId = target.subject.id
					reply.DeniedRule = target.tokenRules[i].name
					break
				}
			}
		}
	}

	if !reply.Allowed {
		if retryAfter > 0 {
			reply.RetryAfter = durationpb.New(retryAfter)
		}

		return reply, nil
	}

	// 2. Token 配额均未超限时，按声明顺序执行请求频率 GCRA 判定。
	for _, target := range targets {
		if len(target.requestRules) == 0 {
			continue
		}

		outcome, err := s.limiter.allowRequests(ctx, target.subject, target.requestRules)
		if err != nil {
			s.logger.ErrorContext(ctx, "policy check Redis operation failed", "err", err,
				"scope", string(target.subject.scope), "namespace", target.subject.namespace, "subject_id", target.subject.id)

			return nil, status.Error(codes.Unavailable, "rate limit backend unavailable")
		}

		retryAfter = max(retryAfter, outcome.retryAfter)
		if reply.Allowed {
			for i, result := range outcome.results {
				if !result.allowed {
					reply.Allowed = false
					reply.DeniedScope = target.protoScope
					reply.DeniedSubjectId = target.subject.id
					reply.DeniedRule = target.requestRules[i].name
					break
				}
			}
		}
	}

	if !reply.Allowed && retryAfter > 0 {
		reply.RetryAfter = durationpb.New(retryAfter)
	}

	return reply, nil
}

// RecordTokens 按准入时间归属的 UTC 分钟/自然日窗口与 event_id 幂等累加实际消耗的 Token 总量。
func (s *PolicyService) RecordTokens(ctx context.Context, req *policyv1.RecordTokensRequest) (*policyv1.RecordTokensReply, error) {
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		s.logger.WarnContext(ctx, "policy record tokens concurrency limit reached")
		return nil, status.Error(codes.ResourceExhausted, "rate limit service is busy")
	}

	eventID, admittedAt, tokens, targets, err := parseRecordTokensRequest(req)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid policy record tokens request", "err", err)
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	for _, target := range targets {
		if err := s.quota.recordTokens(ctx, eventID, admittedAt, tokens, target.subject, target.rules); err != nil {
			s.logger.ErrorContext(ctx, "policy record tokens Redis operation failed", "err", err,
				"scope", string(target.subject.scope), "namespace", target.subject.namespace, "subject_id", target.subject.id)

			return nil, status.Error(codes.Unavailable, "rate limit backend unavailable")
		}
	}

	return &policyv1.RecordTokensReply{}, nil
}
