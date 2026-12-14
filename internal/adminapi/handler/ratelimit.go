package handler

import (
	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func rateLimitFromProto(config *adminv1.RateLimitConfig) *gatewayv1alpha1.RateLimitConfig {
	if config == nil {
		return nil
	}

	var mode gatewayv1alpha1.RateLimitFailureMode
	switch config.GetFailureMode() {
	case adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN:
		mode = gatewayv1alpha1.RateLimitFailureModeFailOpen
	case adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED:
		mode = gatewayv1alpha1.RateLimitFailureModeFailClosed
	}

	rules := make([]gatewayv1alpha1.RateLimitRule, len(config.GetRules()))
	for i, rule := range config.GetRules() {
		var metric gatewayv1alpha1.RateLimitMetric
		switch rule.GetMetric() {
		case adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS:
			metric = gatewayv1alpha1.RateLimitMetricRequests
		case adminv1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS:
			metric = gatewayv1alpha1.RateLimitMetricTokens
		}

		var window gatewayv1alpha1.RateLimitWindow
		switch rule.GetWindow() {
		case adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND:
			window = gatewayv1alpha1.RateLimitWindowSecond
		case adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE:
			window = gatewayv1alpha1.RateLimitWindowMinute
		case adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY:
			window = gatewayv1alpha1.RateLimitWindowDay
		}

		rules[i] = gatewayv1alpha1.RateLimitRule{
			Name:   rule.GetName(),
			Metric: metric,
			Window: window,
			Limit:  rule.GetLimit(),
		}
	}

	return &gatewayv1alpha1.RateLimitConfig{FailureMode: mode, Rules: rules}
}

func rateLimitToProto(config *gatewayv1alpha1.RateLimitConfig) *adminv1.RateLimitConfig {
	if config == nil {
		return nil
	}

	var mode adminv1.RateLimitFailureMode
	switch config.FailureMode {
	case gatewayv1alpha1.RateLimitFailureModeFailOpen:
		mode = adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN
	case gatewayv1alpha1.RateLimitFailureModeFailClosed:
		mode = adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED
	}

	rules := make([]*adminv1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		var metric adminv1.RateLimitMetric
		switch rule.Metric {
		case gatewayv1alpha1.RateLimitMetricRequests:
			metric = adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS
		case gatewayv1alpha1.RateLimitMetricTokens:
			metric = adminv1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS
		}

		var window adminv1.RateLimitWindow
		switch rule.Window {
		case gatewayv1alpha1.RateLimitWindowSecond:
			window = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND
		case gatewayv1alpha1.RateLimitWindowMinute:
			window = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE
		case gatewayv1alpha1.RateLimitWindowDay:
			window = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY
		}

		rules[i] = &adminv1.RateLimitRule{
			Name:   rule.Name,
			Metric: metric,
			Window: window,
			Limit:  rule.Limit,
		}
	}

	return &adminv1.RateLimitConfig{FailureMode: mode, Rules: rules}
}
