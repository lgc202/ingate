package server_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestHTTPRouteRateLimitWritesHTTP(t *testing.T) {
	server, client := crudTestServer(t, nil)
	routes := client.GatewayV1alpha1().HTTPRoutes("team-a")
	const collection = "/api/admin/v1/namespaces/team-a/http-routes"
	const spec = `"parentRefs":[{"name":"edge"}],"rules":[{"backendRefs":[{"name":"backend"}]}]`
	const rateLimit = `{"failureMode":"RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED","rules":[
		{"name":"minute","metric":"RATE_LIMIT_METRIC_REQUESTS","window":"RATE_LIMIT_WINDOW_MINUTE","limit":"600"},
		{"name":"second","metric":"RATE_LIMIT_METRIC_REQUESTS","window":"RATE_LIMIT_WINDOW_SECOND","limit":"20"}]}`

	response := requestResource(server, http.MethodPost, collection, `{`+spec+`,"rateLimit":`+rateLimit+`}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var created adminv1.CreateHTTPRouteReply
	decodeReply(t, response, &created)
	want := &adminv1.RouteRateLimitConfig{
		FailureMode: adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
		Rules: []*adminv1.RateLimitRule{
			{Name: "minute", Metric: adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS, Window: adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE, Limit: 600},
			{Name: "second", Metric: adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS, Window: adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND, Limit: 20},
		},
	}
	if got := created.GetRoute().GetRateLimit(); !proto.Equal(got, want) {
		t.Fatalf("CreateHTTPRoute rate limit = %v, want %v", got, want)
	}

	name := created.GetRoute().GetName()
	stored, err := routes.Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if got := stored.Spec.RateLimit; got == nil || len(got.Rules) != 2 || got.Rules[0].Name != "minute" {
		t.Fatalf("stored rate limit = %+v, want two rules with minute first", got)
	}

	stored.ResourceVersion = "7"
	stored, err = routes.Update(t.Context(), stored, metav1.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	path := collection + "/" + name
	update := fmt.Sprintf(`{%s,"version":%q`, spec, stored.ResourceVersion)
	changed := strings.Replace(rateLimit, "FAIL_CLOSED", "FAIL_OPEN", 1)
	response = requestResource(server, http.MethodPut, path, update+`,"rateLimit":`+changed+`}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var updated adminv1.UpdateHTTPRouteReply
	decodeReply(t, response, &updated)
	want.FailureMode = adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN
	if got := updated.GetRoute().GetRateLimit(); !proto.Equal(got, want) {
		t.Fatalf("UpdateHTTPRoute rate limit = %v, want %v", got, want)
	}

	update = fmt.Sprintf(`{%s,"version":%q`, spec, updated.GetRoute().GetVersion())
	before := len(client.Actions())
	invalid := strings.Replace(changed, "WINDOW_MINUTE", "WINDOW_SECOND", 1)
	response = requestResource(server, http.MethodPut, path, update+`,"rateLimit":`+invalid+`}`)
	requireHTTPStatus(t, response, http.StatusBadRequest)
	if got := len(client.Actions()); got != before {
		t.Errorf("invalid PUT made %d API Server calls, want zero", got-before)
	}

	response = requestResource(server, http.MethodPut, path, update+`}`)
	requireHTTPStatus(t, response, http.StatusOK)
	decodeReply(t, response, &updated)
	if got := updated.GetRoute().GetRateLimit(); got != nil {
		t.Errorf("UpdateHTTPRoute without rateLimit returned %v, want nil", got)
	}

	stored, err = routes.Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if stored.Spec.RateLimit != nil {
		t.Errorf("stored rate limit = %+v after clear, want nil", stored.Spec.RateLimit)
	}
}

func TestHTTPRouteRateLimitValidationParity(t *testing.T) {
	const (
		failOpen   = adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN
		failClosed = adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED
		requests   = adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS
		tokens     = adminv1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS
		second     = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND
		minute     = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE
		day        = adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY
	)

	scheme := runtime.NewScheme()
	if err := gatewayv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("v1alpha1.AddToScheme() error = %v", err)
	}

	parentRefs := []*adminv1.ParentReference{{Name: "edge"}}
	routeRules := []*adminv1.HTTPRouteRule{{BackendRefs: []*adminv1.BackendReference{{Name: "backend"}}}}
	rps := &adminv1.RateLimitRule{Name: "1", Metric: requests, Window: second, Limit: 1}
	rpm := &adminv1.RateLimitRule{Name: strings.Repeat("a", 32), Metric: requests, Window: minute, Limit: 1_000_000_000_000}
	tooMany := make([]*adminv1.RateLimitRule, 9)
	for i := range tooMany {
		tooMany[i] = &adminv1.RateLimitRule{Name: fmt.Sprintf("rule-%d", i), Metric: requests, Window: second, Limit: 1}
	}

	for _, tt := range []struct {
		name     string
		config   *adminv1.RouteRateLimitConfig
		wantRule string
	}{
		{name: "no rate limit"},
		{name: "omitted failure mode", config: &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{rps}}},
		{name: "explicit fail open", config: &adminv1.RouteRateLimitConfig{FailureMode: failOpen, Rules: []*adminv1.RateLimitRule{rps}}},
		{name: "explicit fail closed and distinct windows", config: &adminv1.RouteRateLimitConfig{FailureMode: failClosed, Rules: []*adminv1.RateLimitRule{rps, rpm}}},
		{name: "empty rules", config: &adminv1.RouteRateLimitConfig{}, wantRule: "repeated.min_items"},
		{name: "too many rules", config: &adminv1.RouteRateLimitConfig{Rules: tooMany}, wantRule: "repeated.max_items"},
		{
			name:     "duplicate names across windows",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{rps, {Name: rps.Name, Metric: requests, Window: minute, Limit: 1}}},
			wantRule: "route_rate_limit.rules.unique_names",
		},
		{
			name:     "duplicate metric and window with different names",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{rps, {Name: "other", Metric: requests, Window: second, Limit: 2}}},
			wantRule: "route_rate_limit.rules.unique_metric_windows",
		},
		{
			name:     "invalid name",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "Invalid_name", Metric: requests, Window: second, Limit: 1}}},
			wantRule: "string.pattern",
		},
		{
			name:     "name over 32 characters",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: strings.Repeat("a", 33), Metric: requests, Window: second, Limit: 1}}},
			wantRule: "string.max_len",
		},
		{
			name:     "zero limit",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "rps", Metric: requests, Window: second}}},
			wantRule: "int64.gte_lte",
		},
		{
			name:     "limit above upper bound",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "rps", Metric: requests, Window: second, Limit: 1_000_000_000_001}}},
			wantRule: "int64.gte_lte",
		},
		{
			name:     "unknown failure mode",
			config:   &adminv1.RouteRateLimitConfig{FailureMode: 99, Rules: []*adminv1.RateLimitRule{rps}},
			wantRule: "enum.defined_only",
		},
		{
			name:     "unspecified metric",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "rps", Window: second, Limit: 1}}},
			wantRule: "enum.not_in",
		},
		{
			name:     "unknown window",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "rps", Metric: requests, Window: 99, Limit: 1}}},
			wantRule: "enum.defined_only",
		},
		{
			name:     "tokens are unsupported on HTTPRoute",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "tpm", Metric: tokens, Window: minute, Limit: 1}}},
			wantRule: "http_route.rate_limit.requests_only",
		},
		{
			name:     "day is unsupported on HTTPRoute",
			config:   &adminv1.RouteRateLimitConfig{Rules: []*adminv1.RateLimitRule{{Name: "rpd", Metric: requests, Window: day, Limit: 1}}},
			wantRule: "http_route.rate_limit.requests_only",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			versioned := &gatewayv1alpha1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "api"},
				Spec: gatewayv1alpha1.HTTPRouteSpec{
					ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "edge"}},
					Rules: []gatewayv1alpha1.HTTPRouteRule{{
						BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "backend"}},
					}},
					RateLimit: versionedHTTPRouteRateLimit(tt.config),
				},
			}
			create := &adminv1.CreateHTTPRouteRequest{Namespace: "team-a", ParentRefs: parentRefs, Rules: routeRules, RateLimit: tt.config}
			update := &adminv1.UpdateHTTPRouteRequest{Namespace: "team-a", Name: "api", Version: "1", ParentRefs: parentRefs, Rules: routeRules, RateLimit: tt.config}
			view := &adminv1.HTTPRoute{ParentRefs: parentRefs, Rules: routeRules, RateLimit: tt.config}

			scheme.Default(versioned)
			var internal gateway.HTTPRoute
			if err := scheme.Convert(versioned, &internal, nil); err != nil {
				t.Fatalf("scheme.Convert(HTTPRoute) error = %v", err)
			}

			if errs := gatewayvalidation.ValidateHTTPRoute(&internal); (len(errs) == 0) != (tt.wantRule == "") {
				t.Errorf("ValidateHTTPRoute() errors = %v, want valid %t", errs, tt.wantRule == "")
			}

			for _, msg := range []proto.Message{create, update, view} {
				assertHTTPRouteProtoValidation(t, msg, tt.wantRule)
			}
		})
	}
}

// versionedHTTPRouteRateLimit 构造等价的 Kubernetes 校验输入，未知枚举仍保持非法。
func versionedHTTPRouteRateLimit(config *adminv1.RouteRateLimitConfig) *gatewayv1alpha1.RouteRateLimitConfig {
	if config == nil {
		return nil
	}

	modes := map[adminv1.RateLimitFailureMode]gatewayv1alpha1.RateLimitFailureMode{
		adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_UNSPECIFIED: "",
		adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN:   gatewayv1alpha1.RateLimitFailureModeFailOpen,
		adminv1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED: gatewayv1alpha1.RateLimitFailureModeFailClosed,
	}
	metrics := map[adminv1.RateLimitMetric]gatewayv1alpha1.RateLimitMetric{
		adminv1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS: gatewayv1alpha1.RateLimitMetricRequests,
		adminv1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS:   gatewayv1alpha1.RateLimitMetricTokens,
	}
	windows := map[adminv1.RateLimitWindow]gatewayv1alpha1.RateLimitWindow{
		adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND: gatewayv1alpha1.RateLimitWindowSecond,
		adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE: gatewayv1alpha1.RateLimitWindowMinute,
		adminv1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY:    gatewayv1alpha1.RateLimitWindowDay,
	}

	mode, ok := modes[config.GetFailureMode()]
	if !ok {
		mode = gatewayv1alpha1.RateLimitFailureMode(config.GetFailureMode().String())
	}

	result := &gatewayv1alpha1.RouteRateLimitConfig{FailureMode: mode}
	for _, rule := range config.GetRules() {
		result.Rules = append(result.Rules, gatewayv1alpha1.RateLimitRule{
			Name: rule.GetName(), Metric: metrics[rule.GetMetric()], Window: windows[rule.GetWindow()], Limit: rule.GetLimit(),
		})
	}

	return result
}

func assertHTTPRouteProtoValidation(t *testing.T, msg proto.Message, wantRule string) {
	t.Helper()

	err := protovalidate.Validate(msg)
	if wantRule == "" {
		if err != nil {
			t.Errorf("Validate(%T) error = %v, want nil", msg, err)
		}

		return
	}

	invalid, ok := errors.AsType[*protovalidate.ValidationError](err)
	if !ok {
		t.Fatalf("Validate(%T) error = %v, want a violation of %s", msg, err, wantRule)
	}

	for _, violation := range invalid.ToProto().GetViolations() {
		if violation.GetRuleId() == wantRule {
			return
		}
	}

	t.Errorf("Validate(%T) error = %v, want a violation of %s", msg, err, wantRule)
}
