package handler

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestBackendToProtoOrdersEndpointsWithoutMutatingInput(t *testing.T) {
	endpoints := []gatewayv1alpha1.Endpoint{
		{Address: "b.example.com", Port: 8080, Weight: 3},
		{Address: "a.example.com", Port: 9090, Weight: 2},
		{Address: "a.example.com", Port: 8080, Weight: 1},
	}
	backend := types.Resource[gatewayv1alpha1.BackendSpec]{
		Spec: gatewayv1alpha1.BackendSpec{Endpoints: slices.Clone(endpoints)},
	}

	response := backendToProto(backend)
	got := make([]gatewayv1alpha1.Endpoint, len(response.GetEndpoints()))
	for i, endpoint := range response.GetEndpoints() {
		got[i] = gatewayv1alpha1.Endpoint{
			Address: endpoint.GetAddress(),
			Port:    endpoint.GetPort(),
			Weight:  endpoint.GetWeight(),
		}
	}

	want := []gatewayv1alpha1.Endpoint{
		{Address: "a.example.com", Port: 8080, Weight: 1},
		{Address: "a.example.com", Port: 9090, Weight: 2},
		{Address: "b.example.com", Port: 8080, Weight: 3},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("backendToProto() endpoints mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(endpoints, backend.Spec.Endpoints); diff != "" {
		t.Errorf("backendToProto() modified input (-want +got):\n%s", diff)
	}
}

func TestAccessLogToProtoPreservesRateLimitAndFallback(t *testing.T) {
	record := accesslog.Record{
		Entry: accesslog.Entry{
			StartTime: time.Unix(1800000000, 0), StatusCode: 200, ResponseDetail: "", RateLimitRule: "burst-rps",
		},
		Model: &accesslog.Model{
			RouteName:      "dev/models",
			BackendName:    "dev/deepseek",
			RequestedModel: "coding-best",
			UpstreamModel:  "deepseek-reasoner",
			Fallback:       true,
			AttemptCount:   2,
		},
	}

	got := accessLogToProto(record)
	if got.GetRateLimitRule() != "burst-rps" || !got.GetModel().GetFallback() || got.GetModel().GetAttemptCount() != 2 {
		t.Errorf("accessLogToProto() = %v, want rateLimitRule=burst-rps fallback=true attemptCount=2", got)
	}
}

func TestModelRouteRulesRoundTripPreservesWeightAndPriority(t *testing.T) {
	protoRules := []*adminv1.ModelRouteRule{{
		Name: "coding",
		BackendRefs: []*adminv1.AIBackendReference{
			{Name: "anthropic-a", ModelNameOverride: "claude-opus-4-1", Weight: ptr.To(int32(70)), Priority: 0},
			{Name: "deepseek-b", ModelNameOverride: "deepseek-reasoner", Weight: ptr.To(int32(30)), Priority: 1},
		},
	}}

	k8sRules := modelRouteRulesFromProto(protoRules)
	roundTripped := modelRouteToProto(types.Resource[gatewayv1alpha1.ModelRouteSpec]{
		Spec: gatewayv1alpha1.ModelRouteSpec{Rules: k8sRules},
	})
	refs := roundTripped.GetRules()[0].GetBackendRefs()
	if len(refs) != 2 || refs[0].GetWeight() != 70 || refs[0].GetPriority() != 0 ||
		refs[1].GetWeight() != 30 || refs[1].GetPriority() != 1 {
		t.Errorf("model route refs round-trip = %v, want (70,0) and (30,1)", refs)
	}
}
