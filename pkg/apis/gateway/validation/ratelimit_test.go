package validation

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateRateLimit(t *testing.T) {
	second := gateway.RateLimitRule{
		Name: "1", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowSecond, Limit: 1,
	}
	minute := gateway.RateLimitRule{
		Name: strings.Repeat("a", 32), Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowMinute, Limit: 1_000_000_000_000,
	}
	tokens := gateway.RateLimitRule{
		Name: "token-minute", Metric: gateway.RateLimitMetricTokens, Window: gateway.RateLimitWindowMinute, Limit: 100,
	}
	allowedWindows := map[gateway.RateLimitMetric][]gateway.RateLimitWindow{
		gateway.RateLimitMetricRequests: {gateway.RateLimitWindowSecond, gateway.RateLimitWindowMinute},
		gateway.RateLimitMetricTokens:   {gateway.RateLimitWindowMinute, gateway.RateLimitWindowDay},
	}

	for _, tt := range []struct {
		name      string
		mode      gateway.RateLimitFailureMode
		rules     []gateway.RateLimitRule
		wantField string
		wantType  field.ErrorType
	}{
		{name: "single rule at lower bounds", mode: gateway.RateLimitFailureModeFailOpen, rules: []gateway.RateLimitRule{second}},
		{name: "distinct windows at both bounds", mode: gateway.RateLimitFailureModeFailClosed, rules: []gateway.RateLimitRule{second, minute}},
		{name: "same window with distinct allowed metrics", mode: gateway.RateLimitFailureModeFailOpen, rules: []gateway.RateLimitRule{minute, tokens}},
		{name: "missing failure mode", rules: []gateway.RateLimitRule{second}, wantField: "rateLimit.failureMode", wantType: field.ErrorTypeNotSupported},
		{name: "unknown failure mode", mode: "Ignore", rules: []gateway.RateLimitRule{second}, wantField: "rateLimit.failureMode", wantType: field.ErrorTypeNotSupported},
		{name: "empty rules", mode: gateway.RateLimitFailureModeFailOpen, wantField: "rateLimit.rules", wantType: field.ErrorTypeRequired},
		{name: "more than eight rules", mode: gateway.RateLimitFailureModeFailOpen, rules: make([]gateway.RateLimitRule, 9), wantField: "rateLimit.rules", wantType: field.ErrorTypeTooMany},
		{
			name: "duplicate name across windows", mode: gateway.RateLimitFailureModeFailOpen,
			rules: []gateway.RateLimitRule{
				second, {Name: second.Name, Metric: minute.Metric, Window: minute.Window, Limit: minute.Limit},
			},
			wantField: "rateLimit.rules[1].name", wantType: field.ErrorTypeDuplicate,
		},
		{
			name: "duplicate metric and window with different names", mode: gateway.RateLimitFailureModeFailOpen,
			rules: []gateway.RateLimitRule{
				second, {Name: "another", Metric: second.Metric, Window: second.Window, Limit: second.Limit},
			},
			wantField: "rateLimit.rules[1].window", wantType: field.ErrorTypeDuplicate,
		},
		{
			name: "window belongs to another metric", mode: gateway.RateLimitFailureModeFailOpen,
			rules:     []gateway.RateLimitRule{{Name: tokens.Name, Metric: tokens.Metric, Window: second.Window, Limit: tokens.Limit}},
			wantField: "rateLimit.rules[0].window", wantType: field.ErrorTypeNotSupported,
		},
		{
			name: "zero limit", mode: gateway.RateLimitFailureModeFailOpen,
			rules:     []gateway.RateLimitRule{{Name: second.Name, Metric: second.Metric, Window: second.Window}},
			wantField: "rateLimit.rules[0].limit", wantType: field.ErrorTypeInvalid,
		},
		{
			name: "negative limit", mode: gateway.RateLimitFailureModeFailOpen,
			rules:     []gateway.RateLimitRule{{Name: second.Name, Metric: second.Metric, Window: second.Window, Limit: -1}},
			wantField: "rateLimit.rules[0].limit", wantType: field.ErrorTypeInvalid,
		},
		{
			name: "limit above upper bound", mode: gateway.RateLimitFailureModeFailOpen,
			rules:     []gateway.RateLimitRule{{Name: second.Name, Metric: second.Metric, Window: second.Window, Limit: 1_000_000_000_001}},
			wantField: "rateLimit.rules[0].limit", wantType: field.ErrorTypeInvalid,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateRateLimit(tt.mode, tt.rules, allowedWindows, field.NewPath("rateLimit"))
			if tt.wantField == "" {
				if len(errs) != 0 {
					t.Errorf("validateRateLimit() errors = %v, want none", errs)
				}

				return
			}

			if len(errs) != 1 || errs[0].Field != tt.wantField || errs[0].Type != tt.wantType {
				t.Errorf("validateRateLimit() errors = %v, want %s at %s", errs, tt.wantType, tt.wantField)
			}
		})
	}
}

func TestValidateRateLimitRuleName(t *testing.T) {
	for _, tt := range []struct {
		name     string
		value    string
		wantType field.ErrorType
	}{
		{name: "empty", wantType: field.ErrorTypeRequired},
		{name: "underscore", value: "invalid_name", wantType: field.ErrorTypeInvalid},
		{name: "uppercase", value: "Invalid", wantType: field.ErrorTypeInvalid},
		{name: "too long", value: strings.Repeat("a", 33), wantType: field.ErrorTypeTooLong},
		{name: "leading hyphen", value: "-invalid", wantType: field.ErrorTypeInvalid},
		{name: "trailing hyphen", value: "invalid-", wantType: field.ErrorTypeInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			errs := validateRateLimitRuleName(tt.value, field.NewPath("name"))
			if len(errs) != 1 || errs[0].Field != "name" || errs[0].Type != tt.wantType {
				t.Errorf("validateRateLimitRuleName(%q) errors = %v, want %s at name", tt.value, errs, tt.wantType)
			}
		})
	}
}

func TestValidateRateLimitDoesNotReportDuplicateForInvalidEntries(t *testing.T) {
	allowedWindows := map[gateway.RateLimitMetric][]gateway.RateLimitWindow{
		gateway.RateLimitMetricRequests: {gateway.RateLimitWindowSecond},
	}
	rules := []gateway.RateLimitRule{
		{Name: "", Metric: "Unknown", Window: gateway.RateLimitWindowMinute, Limit: 10},
		{Name: "", Metric: "Unknown", Window: gateway.RateLimitWindowMinute, Limit: 20},
	}

	errs := validateRateLimit(gateway.RateLimitFailureModeFailOpen, rules, allowedWindows, field.NewPath("rateLimit"))
	for _, err := range errs {
		if err.Type == field.ErrorTypeDuplicate {
			t.Errorf("validateRateLimit(invalid entries) emitted spurious duplicate error: %v", err)
		}
	}

	if len(errs) != 4 {
		t.Errorf("validateRateLimit(invalid entries) error count = %d (%v), want 4 (2 required names, 2 unsupported metrics)", len(errs), errs)
	}
}

func TestValidateRateLimitOnModelMCPRouteAndConsumer(t *testing.T) {
	validLimit := &gateway.RateLimitConfig{
		FailureMode: gateway.RateLimitFailureModeFailOpen,
		Rules:       []gateway.RateLimitRule{{Name: "rpm", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowMinute, Limit: 60}},
	}
	tokenLimit := &gateway.RateLimitConfig{
		FailureMode: gateway.RateLimitFailureModeFailOpen,
		Rules: []gateway.RateLimitRule{
			{Name: "rpm", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowMinute, Limit: 60},
			{Name: "tpm", Metric: gateway.RateLimitMetricTokens, Window: gateway.RateLimitWindowMinute, Limit: 100000},
			{Name: "tpd", Metric: gateway.RateLimitMetricTokens, Window: gateway.RateLimitWindowDay, Limit: 1000000},
		},
	}
	invalidTokenSecond := &gateway.RateLimitConfig{
		FailureMode: gateway.RateLimitFailureModeFailOpen,
		Rules:       []gateway.RateLimitRule{{Name: "tps", Metric: gateway.RateLimitMetricTokens, Window: gateway.RateLimitWindowSecond, Limit: 100}},
	}

	modelRoute := &gateway.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "dev", Name: "chat"},
		Spec: gateway.ModelRouteSpec{
			ParentRefs: []gateway.ParentReference{{Name: "edge"}},
			Rules:      []gateway.ModelRouteRule{{BackendRefs: []gateway.AIBackendReference{{Name: "openai"}}}},
			RateLimit:  tokenLimit,
		},
	}
	if errs := ValidateModelRoute(modelRoute); len(errs) != 0 {
		t.Errorf("ValidateModelRoute(valid request+token rateLimit) = %v, want none", errs)
	}

	modelRoute.Spec.RateLimit = invalidTokenSecond
	if errs := ValidateModelRoute(modelRoute); len(errs) != 1 || errs[0].Field != "spec.rateLimit.rules[0].window" {
		t.Errorf("ValidateModelRoute(tokens per second) = %v, want unsupported window error", errs)
	}

	mcpRoute := &gateway.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "dev", Name: "tools"},
		Spec: gateway.MCPRouteSpec{
			ParentRefs:  []gateway.ParentReference{{Name: "edge"}},
			BackendRefs: []gateway.MCPBackendReference{{Name: "docs", ToolPrefix: "docs"}},
			RateLimit:   validLimit,
		},
	}
	if errs := ValidateMCPRoute(mcpRoute); len(errs) != 0 {
		t.Errorf("ValidateMCPRoute(valid rateLimit) = %v, want none", errs)
	}

	mcpRoute.Spec.RateLimit = tokenLimit
	if errs := ValidateMCPRoute(mcpRoute); len(errs) != 2 || errs[0].Field != "spec.rateLimit.rules[1].metric" {
		t.Errorf("ValidateMCPRoute(tokens metric) = %v, want unsupported metric errors", errs)
	}

	consumer := &gateway.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: "dev", Name: "app-a"},
		Spec: gateway.ConsumerSpec{
			DisplayName: "App A",
			RateLimit:   tokenLimit,
		},
	}
	if errs := ValidateConsumer(consumer); len(errs) != 0 {
		t.Errorf("ValidateConsumer(valid request+token rateLimit) = %v, want none", errs)
	}

	consumer.Spec.RateLimit = invalidTokenSecond
	if errs := ValidateConsumer(consumer); len(errs) != 1 || errs[0].Field != "spec.rateLimit.rules[0].window" {
		t.Errorf("ValidateConsumer(tokens per second) = %v, want unsupported window error", errs)
	}
}
