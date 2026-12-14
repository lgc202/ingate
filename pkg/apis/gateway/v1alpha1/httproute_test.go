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
		input *RateLimitConfig
		want  *RateLimitConfig
	}{
		{name: "absent rate limit"},
		{
			name:  "omitted failure mode",
			input: &RateLimitConfig{Rules: rules},
			want:  &RateLimitConfig{FailureMode: RateLimitFailureModeFailOpen, Rules: rules},
		},
		{
			name:  "explicit failure mode",
			input: &RateLimitConfig{FailureMode: RateLimitFailureModeFailClosed, Rules: rules},
			want:  &RateLimitConfig{FailureMode: RateLimitFailureModeFailClosed, Rules: rules},
		},
		{
			name:  "unknown failure mode reaches validation",
			input: &RateLimitConfig{FailureMode: "Ignore", Rules: rules},
			want:  &RateLimitConfig{FailureMode: "Ignore", Rules: rules},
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

func TestRateLimitDefaultingAcrossResources(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v", err)
	}

	rules := []RateLimitRule{{Name: "rpm", Metric: RateLimitMetricRequests, Window: RateLimitWindowMinute, Limit: 60}}
	want := &RateLimitConfig{FailureMode: RateLimitFailureModeFailOpen, Rules: rules}

	modelRoute := &ModelRoute{Spec: ModelRouteSpec{RateLimit: &RateLimitConfig{Rules: rules}}}
	scheme.Default(modelRoute)
	if diff := cmp.Diff(want, modelRoute.Spec.RateLimit); diff != "" {
		t.Errorf("ModelRoute rate limit mismatch (-want +got):\n%s", diff)
	}

	mcpRoute := &MCPRoute{Spec: MCPRouteSpec{RateLimit: &RateLimitConfig{Rules: rules}}}
	scheme.Default(mcpRoute)
	if diff := cmp.Diff(want, mcpRoute.Spec.RateLimit); diff != "" {
		t.Errorf("MCPRoute rate limit mismatch (-want +got):\n%s", diff)
	}

	consumer := &Consumer{Spec: ConsumerSpec{DisplayName: "Team A", RateLimit: &RateLimitConfig{Rules: rules}}}
	scheme.Default(consumer)
	if diff := cmp.Diff(want, consumer.Spec.RateLimit); diff != "" {
		t.Errorf("Consumer rate limit mismatch (-want +got):\n%s", diff)
	}
}
