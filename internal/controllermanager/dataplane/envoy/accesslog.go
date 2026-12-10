package envoy

import (
	"fmt"

	accesslogv3 "github.com/envoyproxy/go-control-plane/envoy/config/accesslog/v3"
	mutationv3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	grpcaccesslogv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/grpc/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	earlymutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const accessLogCluster = "internal/als"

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

	// 在 HCM 生成 ID 前清除客户端值。公网访问记录和 AI 详情使用同一个网关 ID。
	mutation, err := anypb.New(&earlymutationv3.HeaderMutation{Mutations: []*mutationv3.HeaderMutation{{
		Action: &mutationv3.HeaderMutation_Remove{Remove: "x-request-id"},
	}}})
	if err != nil {
		return fmt.Errorf("marshal access log request identity mutation: %w", err)
	}

	hcm.EarlyHeaderMutationExtensions = []*corev3.TypedExtensionConfig{{
		Name: "envoy.http.early_header_mutation.header_mutation", TypedConfig: mutation,
	}}
	hcm.GenerateRequestId = wrapperspb.Bool(true)
	hcm.AlwaysSetRequestIdInResponse = true
	hcm.AccessLog = []*accesslogv3.AccessLog{{
		Name:       "envoy.access_loggers.http_grpc",
		ConfigType: &accesslogv3.AccessLog_TypedConfig{TypedConfig: config},
	}}

	return nil
}
