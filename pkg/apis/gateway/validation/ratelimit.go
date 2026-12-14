package validation

import (
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

const (
	maxRateLimitRules     = 8
	maxRateLimitNameLen   = 32
	maxRateLimitRuleLimit = 1_000_000_000_000
)

var requestRateLimitWindows = map[gateway.RateLimitMetric][]gateway.RateLimitWindow{
	gateway.RateLimitMetricRequests: {gateway.RateLimitWindowSecond, gateway.RateLimitWindowMinute},
}

var aiRateLimitWindows = map[gateway.RateLimitMetric][]gateway.RateLimitWindow{
	gateway.RateLimitMetricRequests: {gateway.RateLimitWindowSecond, gateway.RateLimitWindowMinute},
	gateway.RateLimitMetricTokens:   {gateway.RateLimitWindowMinute, gateway.RateLimitWindowDay},
}

type rateLimitMetricWindow struct {
	metric gateway.RateLimitMetric
	window gateway.RateLimitWindow
}

// validateRateLimit 校验共享约束及当前资源为各计量维度允许的窗口。
func validateRateLimit(
	failureMode gateway.RateLimitFailureMode,
	rules []gateway.RateLimitRule,
	allowedWindows map[gateway.RateLimitMetric][]gateway.RateLimitWindow,
	path *field.Path,
) field.ErrorList {
	var errs field.ErrorList
	if failureMode != gateway.RateLimitFailureModeFailOpen && failureMode != gateway.RateLimitFailureModeFailClosed {
		errs = append(errs, field.NotSupported(path.Child("failureMode"), failureMode, []gateway.RateLimitFailureMode{
			gateway.RateLimitFailureModeFailOpen,
			gateway.RateLimitFailureModeFailClosed,
		}))
	}

	rulesPath := path.Child("rules")
	if len(rules) == 0 {
		return append(errs, field.Required(rulesPath, "at least one rule is required"))
	}

	if len(rules) > maxRateLimitRules {
		return append(errs, field.TooMany(rulesPath, len(rules), maxRateLimitRules))
	}

	seenNames := make(map[string]bool, len(rules))
	seenMetricWindows := make(map[rateLimitMetricWindow]bool, len(rules))
	for i, rule := range rules {
		rulePath := rulesPath.Index(i)
		errs = append(errs, validateRateLimitRule(rule, allowedWindows, rulePath)...)

		if rule.Name != "" {
			if seenNames[rule.Name] {
				errs = append(errs, field.Duplicate(rulePath.Child("name"), rule.Name))
			}

			seenNames[rule.Name] = true
		}

		if windows, supported := allowedWindows[rule.Metric]; supported && slices.Contains(windows, rule.Window) {
			key := rateLimitMetricWindow{metric: rule.Metric, window: rule.Window}
			if seenMetricWindows[key] {
				errs = append(errs, field.Duplicate(rulePath.Child("window"), rule.Window))
			}

			seenMetricWindows[key] = true
		}
	}

	return errs
}

func validateRateLimitRule(
	rule gateway.RateLimitRule,
	allowedWindows map[gateway.RateLimitMetric][]gateway.RateLimitWindow,
	path *field.Path,
) field.ErrorList {
	errs := validateRateLimitRuleName(rule.Name, path.Child("name"))
	windows, supported := allowedWindows[rule.Metric]
	switch {
	case !supported:
		metrics := slices.Sorted(maps.Keys(allowedWindows))
		errs = append(errs, field.NotSupported(path.Child("metric"), rule.Metric, metrics))
	case !slices.Contains(windows, rule.Window):
		errs = append(errs, field.NotSupported(path.Child("window"), rule.Window, windows))
	}

	if rule.Limit < 1 || rule.Limit > maxRateLimitRuleLimit {
		errs = append(errs, field.Invalid(path.Child("limit"), rule.Limit, "must be between 1 and 1000000000000"))
	}

	return errs
}

func validateRateLimitRuleName(name string, path *field.Path) field.ErrorList {
	if name == "" {
		return field.ErrorList{field.Required(path, "is required")}
	}

	if len(name) > maxRateLimitNameLen {
		return field.ErrorList{field.TooLong(path, name, maxRateLimitNameLen)}
	}

	if messages := validation.IsDNS1123Label(name); len(messages) > 0 {
		return field.ErrorList{field.Invalid(path, name, strings.Join(messages, "; "))}
	}

	return nil
}
