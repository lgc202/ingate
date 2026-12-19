package extproc

import (
	"context"

	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

func (s *Server) checkHTTPRouteRateLimit(ctx context.Context, pol snapshot.HTTPRoutePolicy) *extprocsvcv3.ProcessingResponse {
	return s.checkRequestRateLimit(ctx, policyv1.LimitScope_LIMIT_SCOPE_HTTP_ROUTE, pol.Namespace, pol.RouteName, pol.RateLimit)
}

func (s *Server) checkConsumerRateLimit(ctx context.Context, id snapshot.ConsumerIdentity) *extprocsvcv3.ProcessingResponse {
	return s.checkRequestRateLimit(ctx, policyv1.LimitScope_LIMIT_SCOPE_CONSUMER, id.Namespace, id.ConsumerUID, id.RateLimit)
}

func (s *Server) checkAccountRateLimit(ctx context.Context, rule snapshot.AccountRule, principal string) *extprocsvcv3.ProcessingResponse {
	return s.checkRequestRateLimit(ctx, policyv1.LimitScope_LIMIT_SCOPE_CONSUMER, rule.Namespace, "account:"+principal, rule.RateLimit)
}

func (s *Server) checkRequestRateLimit(
	ctx context.Context,
	scope policyv1.LimitScope,
	namespace, subjectID string,
	limit *snapshot.RateLimit,
) *extprocsvcv3.ProcessingResponse {
	if s.policy == nil || limit == nil || len(limit.Rules) == 0 {
		return nil
	}

	rules := make([]*policyv1.LimitRule, 0, len(limit.Rules))
	for _, r := range limit.Rules {
		if r.Metric != snapshot.RateLimitMetricRequests {
			continue
		}

		rules = append(rules, &policyv1.LimitRule{
			Name:   r.Name,
			Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS,
			Window: toPolicyWindow(r.Window),
			Limit:  r.Limit,
			Hits:   1,
		})
	}

	if len(rules) == 0 {
		return nil
	}

	reply, err := s.policy.CheckLimits(ctx, &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{{
			Scope:     scope,
			Namespace: namespace,
			SubjectId: subjectID,
			Rules:     rules,
		}},
	})
	if err != nil {
		if limit.FailClosed {
			return immediateErrorResponse(typev3.StatusCode_ServiceUnavailable, "rate limit backend unavailable", 0)
		}

		return nil
	}

	if !reply.GetAllowed() {
		retryAfter := int64(reply.GetRetryAfter().AsDuration().Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}

		return immediateErrorResponse(typev3.StatusCode_TooManyRequests, "rate limit exceeded", retryAfter)
	}

	return nil
}

func toPolicyWindow(w snapshot.RateLimitWindow) policyv1.LimitWindow {
	switch w {
	case snapshot.RateLimitWindowSecond:
		return policyv1.LimitWindow_LIMIT_WINDOW_SECOND
	case snapshot.RateLimitWindowDay:
		return policyv1.LimitWindow_LIMIT_WINDOW_DAY
	default:
		return policyv1.LimitWindow_LIMIT_WINDOW_MINUTE
	}
}
