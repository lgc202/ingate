package store

import (
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func rateLimitFromDB(config *jsonb.RateLimit) *gatewayv1alpha1.RateLimitConfig {
	if config == nil {
		return nil
	}

	rules := make([]gatewayv1alpha1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = gatewayv1alpha1.RateLimitRule{
			Name:   rule.Name,
			Metric: gatewayv1alpha1.RateLimitMetric(rule.Metric),
			Window: gatewayv1alpha1.RateLimitWindow(rule.Window),
			Limit:  rule.Limit,
		}
	}

	return &gatewayv1alpha1.RateLimitConfig{
		FailureMode: gatewayv1alpha1.RateLimitFailureMode(config.FailureMode),
		Rules:       rules,
	}
}
