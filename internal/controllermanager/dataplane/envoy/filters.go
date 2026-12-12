package envoy

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	mutationv3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	rlsconfigv3 "github.com/envoyproxy/go-control-plane/envoy/config/ratelimit/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	grpcaccesslogv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/grpc/v3"
	ratelimitv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ratelimit/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	earlymutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/ratelimit/descriptor"
	"github.com/lgc202/ingate/pkg/apis/gateway"
)

const (
	accessLogCluster     = "internal/als"
	policyRLSCluster     = "internal/policy-rls"
	failOpenFilterName   = "ingate.filters.http.ratelimit.fail_open"
	failClosedFilterName = "ingate.filters.http.ratelimit.fail_closed"
	failOpenStage        = 0
	failClosedStage      = 1
)

func configureAccessLog(hcm *hcmv3.HttpConnectionManager) error {
	// Envoy 原生 gRPC ALS 将流的动态元数据写入 CommonProperties.Metadata，包含限流规则归因。
	config, err := anypb.New(&grpcaccesslogv3.HttpGrpcAccessLogConfig{
		CommonConfig: &grpcaccesslogv3.CommonGrpcAccessLogConfig{
			LogName: accesslog.PublicLogName,
			GrpcService: &corev3.GrpcService{
				TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
					EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{ClusterName: accessLogCluster},
				},
			},
			TransportApiVersion: corev3.ApiVersion_V3,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal Envoy access log: %w", err)
	}

	// 在 HCM 生成 ID 前清除客户端值，确保公网访问记录和 AI 详情使用同一个网关 ID。
	mutation, err := anypb.New(&earlymutationv3.HeaderMutation{Mutations: []*mutationv3.HeaderMutation{{
		Action: &mutationv3.HeaderMutation_Remove{Remove: "x-request-id"},
	}}})
	if err != nil {
		return fmt.Errorf("marshal access log request identity mutation: %w", err)
	}

	hcm.EarlyHeaderMutationExtensions = []*corev3.TypedExtensionConfig{{
		Name:        "envoy.http.early_header_mutation.header_mutation",
		TypedConfig: mutation,
	}}
	hcm.GenerateRequestId = wrapperspb.Bool(true)
	hcm.AlwaysSetRequestIdInResponse = true
	hcm.AccessLog = []*accesslogv3.AccessLog{{
		Name:       "envoy.access_loggers.http_grpc",
		ConfigType: &accesslogv3.AccessLog_TypedConfig{TypedConfig: config},
	}}

	return nil
}

func newRateLimitFilters(openTimeout, closedTimeout time.Duration) ([]*hcmv3.HttpFilter, error) {
	service := &rlsconfigv3.RateLimitServiceConfig{
		TransportApiVersion: corev3.ApiVersion_V3,
		GrpcService: &corev3.GrpcService{TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
			EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{ClusterName: policyRLSCluster},
		}},
	}
	open, err := newRateLimitFilter(failOpenFilterName, &ratelimitv3.RateLimit{
		Domain:            descriptor.Domain,
		Stage:             failOpenStage,
		Timeout:           durationpb.New(openTimeout),
		RateLimitService:  service,
		MetadataNamespace: accesslog.RateLimitMetadataNamespace,
	})
	if err != nil {
		return nil, err
	}

	closed, err := newRateLimitFilter(failClosedFilterName, &ratelimitv3.RateLimit{
		Domain:            descriptor.Domain,
		Stage:             failClosedStage,
		Timeout:           durationpb.New(closedTimeout),
		FailureModeDeny:   true,
		StatusOnError:     &typev3.HttpStatus{Code: typev3.StatusCode_ServiceUnavailable},
		RateLimitService:  service,
		MetadataNamespace: accesslog.RateLimitMetadataNamespace,
	})
	if err != nil {
		return nil, err
	}

	return []*hcmv3.HttpFilter{open, closed}, nil
}

func newRateLimitFilter(name string, config *ratelimitv3.RateLimit) (*hcmv3.HttpFilter, error) {
	typed, err := anypb.New(config)
	if err != nil {
		return nil, fmt.Errorf("marshal rate limit filter %q: %w", name, err)
	}

	return &hcmv3.HttpFilter{Name: name, ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: typed}}, nil
}

func newRouteRateLimits(config *dataplane.RouteRateLimit) []*routev3.RateLimit {
	if config == nil {
		return nil
	}

	stage := uint32(failOpenStage)
	if config.FailureMode == gateway.RateLimitFailureModeFailClosed {
		stage = failClosedStage
	}

	// 同一 stage 的描述符由 Envoy 合并进一次 RLS 请求，由 Policy 逐条判定。
	limits := make([]*routev3.RateLimit, 0, len(config.Rules))
	for _, rule := range config.Rules {
		limits = append(limits, &routev3.RateLimit{
			Stage: wrapperspb.UInt32(stage),
			Actions: []*routev3.RateLimit_Action{
				genericRateLimitKey(descriptor.KeyVersion, descriptor.Version),
				genericRateLimitKey(descriptor.KeyScope, descriptor.ScopeHTTPRoute),
				genericRateLimitKey(descriptor.KeyNamespace, config.Namespace),
				genericRateLimitKey(descriptor.KeyRoute, config.Name),
				genericRateLimitKey(descriptor.KeyRule, rule.Name),
				genericRateLimitKey(descriptor.KeyUnit, strings.ToLower(string(rule.Window))),
				genericRateLimitKey(descriptor.KeyLimit, strconv.FormatInt(rule.Limit, 10)),
			},
		})
	}

	return limits
}

func genericRateLimitKey(key, value string) *routev3.RateLimit_Action {
	return &routev3.RateLimit_Action{ActionSpecifier: &routev3.RateLimit_Action_GenericKey_{
		GenericKey: &routev3.RateLimit_Action_GenericKey{DescriptorKey: key, DescriptorValue: value},
	}}
}
