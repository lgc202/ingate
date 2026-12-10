package integration

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	descriptorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/google/go-cmp/cmp"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/envoy"
	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	"github.com/lgc202/ingate/internal/policy/rls"
	"github.com/lgc202/ingate/pkg/apis/gateway"
)

type contractRateLimitEngine struct {
	calls   int
	subject ratelimit.Subject
	rules   []ratelimit.Rule
}

func (e *contractRateLimitEngine) AllowRequests(_ context.Context, subject ratelimit.Subject, rules []ratelimit.Rule) (ratelimit.Decision, error) {
	e.calls++
	e.subject, e.rules = subject, rules

	return ratelimit.Decision{
		RetryAfter: 12 * time.Second,
		Results:    []ratelimit.RuleResult{{Allowed: false}, {Allowed: true}},
	}, nil
}

func TestPolicyRLSDescriptorContract(t *testing.T) {
	config := dataplane.Config{
		Backends: []dataplane.Backend{{
			Name: "orders", Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 9000, Weight: 1}},
		}},
		Listeners: []dataplane.Listener{{
			Port: 8080, Hosts: []dataplane.Host{{
				Name: "gateway/orders", Routes: []dataplane.Route{{
					Name: "orders", Path: "/orders", PathType: dataplane.PathMatchPrefix, BackendName: "orders",
					RateLimit: &dataplane.RouteRateLimit{
						Namespace: "team-a", Name: "orders",
						RouteRateLimitConfig: gateway.RouteRateLimitConfig{
							FailureMode: gateway.RateLimitFailureModeFailClosed,
							Rules: []gateway.RateLimitRule{
								{Name: "steady", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowMinute, Limit: 1_000_000_000_000},
								{Name: "burst", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowSecond, Limit: 5},
							},
						},
					},
				}},
			}},
		}},
	}
	publisher := envoy.NewPublisher("", "", envoy.WithPolicyRLSSocket("/run/ingate/policy-rls.sock"))
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	cache := publisher.DiscoveryCache().(cachev3.SnapshotCache)
	snapshot, err := cache.GetSnapshot(aidataplanev1.SharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	routes := snapshot.GetResources(resourcev3.RouteType)["route/8080"].(*routev3.RouteConfiguration)
	route := routes.GetVirtualHosts()[0].GetRoutes()[0]
	limits := route.GetRoute().GetRateLimits()

	request := &envoyrls.RateLimitRequest{Domain: "ingate"}
	var descriptors [][]string
	for _, limit := range limits {
		if limit.GetStage().GetValue() != 1 {
			t.Errorf("rate limit stage = %d, want 1", limit.GetStage().GetValue())
		}

		descriptor := new(descriptorv3.RateLimitDescriptor)
		var entries []string
		for _, action := range limit.GetActions() {
			key := action.GetGenericKey()
			if key == nil {
				t.Fatalf("descriptor action = %v, want GenericKey", action)
			}

			descriptor.Entries = append(descriptor.Entries, &descriptorv3.RateLimitDescriptor_Entry{
				Key: key.GetDescriptorKey(), Value: key.GetDescriptorValue(),
			})
			entries = append(entries, key.GetDescriptorKey()+"="+key.GetDescriptorValue())
		}

		request.Descriptors = append(request.Descriptors, descriptor)
		descriptors = append(descriptors, entries)
	}

	wantDescriptors := [][]string{
		{"v=1", "scope=http_route", "ns=team-a", "route=orders", "rule=steady", "unit=minute", "limit=1000000000000"},
		{"v=1", "scope=http_route", "ns=team-a", "route=orders", "rule=burst", "unit=second", "limit=5"},
	}
	if diff := cmp.Diff(wantDescriptors, descriptors); diff != "" {
		t.Errorf("compiled descriptors (-want +got):\n%s", diff)
	}

	engine := new(contractRateLimitEngine)
	server := rls.New(engine, slog.New(slog.NewTextHandler(io.Discard, nil)), 1)
	response, err := server.ShouldRateLimit(t.Context(), request)
	if err != nil {
		t.Fatalf("ShouldRateLimit(compiled descriptors) error = %v, want nil", err)
	}

	wantSubject := ratelimit.Subject{Scope: ratelimit.ScopeHTTPRoute, Namespace: "team-a", ID: "orders"}
	wantRules := []ratelimit.Rule{
		{Name: "steady", Window: ratelimit.WindowMinute, Limit: 1_000_000_000_000, Hits: 1},
		{Name: "burst", Window: ratelimit.WindowSecond, Limit: 5, Hits: 1},
	}
	if engine.calls != 1 || engine.subject != wantSubject {
		t.Errorf("ShouldRateLimit engine calls/subject = %d/%v, want 1/%v", engine.calls, engine.subject, wantSubject)
	}

	if diff := cmp.Diff(wantRules, engine.rules); diff != "" {
		t.Errorf("RLS engine rules (-want +got):\n%s", diff)
	}

	if response.GetOverallCode() != envoyrls.RateLimitResponse_OVER_LIMIT || len(response.GetStatuses()) != 2 ||
		response.GetStatuses()[0].GetCode() != envoyrls.RateLimitResponse_OVER_LIMIT || response.GetStatuses()[1].GetCode() != envoyrls.RateLimitResponse_OK {
		t.Errorf("ShouldRateLimit(compiled descriptors) response = %v, want first rule over limit and second rule allowed", response)
	}

	metadata := response.GetDynamicMetadata().GetFields()
	if metadata["decision"].GetStringValue() != "over_limit" || metadata["rule"].GetStringValue() != "steady" ||
		metadata["route"].GetStringValue() != "team-a/orders" {
		t.Errorf("ShouldRateLimit(compiled descriptors) metadata = %v, want over_limit for steady on team-a/orders", metadata)
	}
}
