package v1alpha1

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestHTTPRouteRateLimitDefaulting(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v", err)
	}

	rules := []RateLimitRule{{Name: "rps", Metric: RateLimitMetricRequests, Window: RateLimitWindowSecond, Limit: 10}}
	for _, tt := range []struct {
		name  string
		input *RouteRateLimitConfig
		want  *RouteRateLimitConfig
	}{
		{name: "absent rate limit"},
		{
			name:  "omitted failure mode",
			input: &RouteRateLimitConfig{Rules: rules},
			want:  &RouteRateLimitConfig{FailureMode: RateLimitFailureModeFailOpen, Rules: rules},
		},
		{
			name:  "explicit failure mode",
			input: &RouteRateLimitConfig{FailureMode: RateLimitFailureModeFailClosed, Rules: rules},
			want:  &RouteRateLimitConfig{FailureMode: RateLimitFailureModeFailClosed, Rules: rules},
		},
		{
			name:  "unknown failure mode reaches validation",
			input: &RouteRateLimitConfig{FailureMode: "Ignore", Rules: rules},
			want:  &RouteRateLimitConfig{FailureMode: "Ignore", Rules: rules},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := &HTTPRoute{Spec: HTTPRouteSpec{RateLimit: tt.input.DeepCopy()}}

			scheme.Default(route)

			if diff := cmp.Diff(tt.want, route.Spec.RateLimit); diff != "" {
				t.Errorf("HTTPRoute rate limit mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
