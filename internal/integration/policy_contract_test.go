package integration

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	descriptorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/google/go-cmp/cmp"
	"github.com/redis/go-redis/v9"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/envoy"
	"github.com/lgc202/ingate/internal/policy/ratelimit"
	"github.com/lgc202/ingate/pkg/apis/gateway"
)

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
								{Name: "burst", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowSecond, Limit: 2},
							},
						},
					},
				}},
			}},
		}},
	}
	publisher := envoy.NewPublisher("", "", envoy.WithPolicySocket("/run/ingate/policy.sock"))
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
		{"v=1", "scope=http_route", "ns=team-a", "route=orders", "rule=burst", "unit=second", "limit=2"},
	}
	if diff := cmp.Diff(wantDescriptors, descriptors); diff != "" {
		t.Errorf("compiled descriptors (-want +got):\n%s", diff)
	}

	mini := miniredis.RunT(t)
	mini.SetTime(time.Unix(1800000000, 0))
	redisClient := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() {
		if err := redisClient.Close(); err != nil {
			t.Error(err)
		}
	})

	service := ratelimit.NewService(redisClient, slog.New(slog.NewTextHandler(io.Discard, nil)), 1)
	for i := range 2 {
		response, err := service.ShouldRateLimit(t.Context(), request)
		if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OK {
			t.Fatalf("ShouldRateLimit(attempt %d) = %v, %v, want OK", i+1, response, err)
		}
	}

	response, err := service.ShouldRateLimit(t.Context(), request)
	if err != nil {
		t.Fatalf("ShouldRateLimit(over limit) error = %v, want nil", err)
	}

	if response.GetOverallCode() != envoyrls.RateLimitResponse_OVER_LIMIT || len(response.GetStatuses()) != 2 ||
		response.GetStatuses()[0].GetCode() != envoyrls.RateLimitResponse_OK ||
		response.GetStatuses()[1].GetCode() != envoyrls.RateLimitResponse_OVER_LIMIT {
		t.Errorf("ShouldRateLimit(over limit) response = %v, want steady allowed and burst over limit", response)
	}

	metadata := response.GetDynamicMetadata().GetFields()
	if metadata["decision"].GetStringValue() != "over_limit" || metadata["rule"].GetStringValue() != "burst" ||
		metadata["route"].GetStringValue() != "team-a/orders" {
		t.Errorf("ShouldRateLimit(over limit) metadata = %v, want over_limit for burst on team-a/orders", metadata)
	}
}
