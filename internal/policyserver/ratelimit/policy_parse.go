package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"time"

	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

const (
	maxCheckTargets       = 4
	maxTokenRulesPerScope = 4
)

type parsedCheckTarget struct {
	protoScope   policyv1.LimitScope
	subject      subject
	requestRules []rule
	tokenRules   []tokenRule
}

type parsedRecordTarget struct {
	subject subject
	rules   []tokenRule
}

type metricWindowKey struct {
	metric policyv1.LimitMetric
	window rateWindow
}

func parseCheckRequest(req *policyv1.CheckLimitsRequest) ([]parsedCheckTarget, error) {
	rawTargets := req.GetTargets()
	if len(rawTargets) == 0 || len(rawTargets) > maxCheckTargets {
		return nil, fmt.Errorf("targets must contain 1 to %d entries", maxCheckTargets)
	}

	seen := make(map[subject]bool, len(rawTargets))
	targets := make([]parsedCheckTarget, 0, len(rawTargets))
	for i, raw := range rawTargets {
		target, err := parseCheckTarget(raw)
		if err != nil {
			return nil, fmt.Errorf("target %d: %w", i+1, err)
		}

		if seen[target.subject] {
			return nil, fmt.Errorf("target %d duplicates an earlier subject", i+1)
		}

		seen[target.subject] = true
		targets = append(targets, target)
	}

	return targets, nil
}

func parseCheckTarget(raw *policyv1.LimitTarget) (parsedCheckTarget, error) {
	scope, err := parseLimitScope(raw.GetScope())
	if err != nil {
		return parsedCheckTarget{}, err
	}

	target := subject{
		scope:     scope,
		namespace: raw.GetNamespace(),
		id:        raw.GetSubjectId(),
	}
	if err := target.validate(); err != nil {
		return parsedCheckTarget{}, err
	}

	rawRules := raw.GetRules()
	if len(rawRules) == 0 || len(rawRules) > maxRules {
		return parsedCheckTarget{}, fmt.Errorf("rate limit rules must contain 1 to %d entries", maxRules)
	}

	seenNames := make(map[string]bool, len(rawRules))
	seenMetricWindows := make(map[metricWindowKey]bool, len(rawRules))
	var requestRules []rule
	var tokenRules []tokenRule

	for i, item := range rawRules {
		metric, err := parseLimitMetric(item.GetMetric())
		if err != nil {
			return parsedCheckTarget{}, fmt.Errorf("rule %d: %w", i+1, err)
		}

		window, err := parseLimitWindow(item.GetWindow())
		if err != nil {
			return parsedCheckTarget{}, fmt.Errorf("rule %d: %w", i+1, err)
		}

		name := item.GetName()
		if !validKeyPart(name, 32) {
			return parsedCheckTarget{}, fmt.Errorf("rule %d: invalid rate limit rule name", i+1)
		}

		if seenNames[name] {
			return parsedCheckTarget{}, fmt.Errorf("rule %d has a duplicate name", i+1)
		}

		mwKey := metricWindowKey{metric: metric, window: window}
		if seenMetricWindows[mwKey] {
			return parsedCheckTarget{}, fmt.Errorf("rule %d has a duplicate metric and window", i+1)
		}

		limit := item.GetLimit()
		if limit < 1 || limit > min(int64(maxLimit), math.MaxInt) {
			return parsedCheckTarget{}, fmt.Errorf("rule %d: invalid rate limit limit", i+1)
		}

		switch metric {
		case policyv1.LimitMetric_LIMIT_METRIC_REQUESTS:
			if window != windowSecond && window != windowMinute {
				return parsedCheckTarget{}, fmt.Errorf("rule %d: unsupported request rate limit window", i+1)
			}

			hits := item.GetHits()
			if hits < 1 || hits > math.MaxInt {
				return parsedCheckTarget{}, fmt.Errorf("rule %d: invalid rate limit hits", i+1)
			}

			requestRules = append(requestRules, rule{
				name:   name,
				window: window,
				limit:  limit,
				hits:   hits,
			})
		case policyv1.LimitMetric_LIMIT_METRIC_TOKENS:
			if scope != scopeModelRoute && scope != scopeConsumer {
				return parsedCheckTarget{}, fmt.Errorf("rule %d: token quota is only supported for model_route and consumer", i+1)
			}

			if window != windowMinute && window != windowDay {
				return parsedCheckTarget{}, fmt.Errorf("rule %d: unsupported token quota window", i+1)
			}

			tokenRules = append(tokenRules, tokenRule{
				name:   name,
				window: window,
				limit:  limit,
			})
		}

		seenNames[name] = true
		seenMetricWindows[mwKey] = true
	}

	return parsedCheckTarget{
		protoScope:   raw.GetScope(),
		subject:      target,
		requestRules: requestRules,
		tokenRules:   tokenRules,
	}, nil
}

func parseRecordTokensRequest(req *policyv1.RecordTokensRequest) (string, time.Time, int64, []parsedRecordTarget, error) {
	eventID := req.GetEventId()
	if !validKeyPart(eventID, 128) {
		return "", time.Time{}, 0, nil, errors.New("invalid event_id")
	}

	if req.GetAdmittedAt() == nil || !req.GetAdmittedAt().IsValid() {
		return "", time.Time{}, 0, nil, errors.New("admitted_at is required")
	}

	tokens := req.GetTokens()
	if tokens < 1 || tokens > maxRecordTokens {
		return "", time.Time{}, 0, nil, errors.New("tokens must be between 1 and 1000000000")
	}

	rawTargets := req.GetTargets()
	if len(rawTargets) == 0 || len(rawTargets) > maxCheckTargets {
		return "", time.Time{}, 0, nil, fmt.Errorf("targets must contain 1 to %d entries", maxCheckTargets)
	}

	seen := make(map[subject]bool, len(rawTargets))
	targets := make([]parsedRecordTarget, 0, len(rawTargets))
	for i, raw := range rawTargets {
		target, err := parseRecordTarget(raw)
		if err != nil {
			return "", time.Time{}, 0, nil, fmt.Errorf("target %d: %w", i+1, err)
		}

		if seen[target.subject] {
			return "", time.Time{}, 0, nil, fmt.Errorf("target %d duplicates an earlier subject", i+1)
		}

		seen[target.subject] = true
		targets = append(targets, target)
	}

	return eventID, req.GetAdmittedAt().AsTime().UTC(), tokens, targets, nil
}

func parseRecordTarget(raw *policyv1.TokenTarget) (parsedRecordTarget, error) {
	scope, err := parseLimitScope(raw.GetScope())
	if err != nil {
		return parsedRecordTarget{}, err
	}

	if scope != scopeModelRoute && scope != scopeConsumer {
		return parsedRecordTarget{}, errors.New("token quota is only supported for model_route and consumer")
	}

	target := subject{
		scope:     scope,
		namespace: raw.GetNamespace(),
		id:        raw.GetSubjectId(),
	}
	if err := target.validate(); err != nil {
		return parsedRecordTarget{}, err
	}

	rawRules := raw.GetRules()
	if len(rawRules) == 0 || len(rawRules) > maxTokenRulesPerScope {
		return parsedRecordTarget{}, fmt.Errorf("token rules must contain 1 to %d entries", maxTokenRulesPerScope)
	}

	seenNames := make(map[string]bool, len(rawRules))
	seenWindows := make(map[rateWindow]bool, len(rawRules))
	rules := make([]tokenRule, 0, len(rawRules))
	for i, item := range rawRules {
		name := item.GetName()
		if !validKeyPart(name, 32) {
			return parsedRecordTarget{}, fmt.Errorf("rule %d: invalid token rule name", i+1)
		}

		window, err := parseLimitWindow(item.GetWindow())
		if err != nil || (window != windowMinute && window != windowDay) {
			return parsedRecordTarget{}, fmt.Errorf("rule %d: unsupported token quota window", i+1)
		}

		if seenNames[name] || seenWindows[window] {
			return parsedRecordTarget{}, fmt.Errorf("rule %d has a duplicate name or window", i+1)
		}

		seenNames[name] = true
		seenWindows[window] = true
		rules = append(rules, tokenRule{name: name, window: window})
	}

	return parsedRecordTarget{subject: target, rules: rules}, nil
}

func parseLimitScope(scope policyv1.LimitScope) (subjectScope, error) {
	switch scope {
	case policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE:
		return scopeModelRoute, nil
	case policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE:
		return scopeMCPRoute, nil
	case policyv1.LimitScope_LIMIT_SCOPE_CONSUMER:
		return scopeConsumer, nil
	default:
		return "", errors.New("unsupported rate limit scope")
	}
}

func parseLimitMetric(metric policyv1.LimitMetric) (policyv1.LimitMetric, error) {
	switch metric {
	case policyv1.LimitMetric_LIMIT_METRIC_UNSPECIFIED, policyv1.LimitMetric_LIMIT_METRIC_REQUESTS:
		return policyv1.LimitMetric_LIMIT_METRIC_REQUESTS, nil
	case policyv1.LimitMetric_LIMIT_METRIC_TOKENS:
		return policyv1.LimitMetric_LIMIT_METRIC_TOKENS, nil
	default:
		return policyv1.LimitMetric_LIMIT_METRIC_UNSPECIFIED, errors.New("unsupported rate limit metric")
	}
}

func parseLimitWindow(window policyv1.LimitWindow) (rateWindow, error) {
	switch window {
	case policyv1.LimitWindow_LIMIT_WINDOW_SECOND:
		return windowSecond, nil
	case policyv1.LimitWindow_LIMIT_WINDOW_MINUTE:
		return windowMinute, nil
	case policyv1.LimitWindow_LIMIT_WINDOW_DAY:
		return windowDay, nil
	default:
		return "", errors.New("unsupported rate limit window")
	}
}
