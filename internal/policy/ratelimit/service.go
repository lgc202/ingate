package ratelimit

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"time"

	corepb "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
)

const overLimitBody = `{"code":"RATE_LIMIT_EXCEEDED","message":"too many requests"}`

// Service 实现 Envoy v3 RateLimitService，将 HTTP 限流描述符转换为 Redis GCRA 判定。
type Service struct {
	envoyrls.UnimplementedRateLimitServiceServer

	limiter *rateLimiter
	logger  *slog.Logger
	active  chan struct{}
}

// NewService 创建具有独立非阻塞并发预算的限流 gRPC 服务。
func NewService(client redis.UniversalClient, logger *slog.Logger, maxConcurrent uint32) *Service {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Service{
		limiter: newRateLimiter(client),
		logger:  logger,
		active:  make(chan struct{}, max(1, maxConcurrent)),
	}
}

// ShouldRateLimit 按主体判定全部描述符，并按原请求顺序返回状态。
func (s *Service) ShouldRateLimit(ctx context.Context, req *envoyrls.RateLimitRequest) (*envoyrls.RateLimitResponse, error) {
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		s.logger.WarnContext(ctx, "policy RLS concurrency limit reached")
		return nil, status.Error(codes.ResourceExhausted, "rate limit service is busy")
	}

	groups, err := parseRequest(req)
	if err != nil {
		s.logger.WarnContext(ctx, "invalid policy RLS request", "err", err)
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	response := &envoyrls.RateLimitResponse{
		OverallCode: envoyrls.RateLimitResponse_OK,
		Statuses:    make([]*envoyrls.RateLimitResponse_DescriptorStatus, len(req.GetDescriptors())),
	}
	firstDenied := len(response.Statuses)
	var deniedRoute, deniedRule string
	var retryAfter time.Duration

	// 不同主体跨槽，分别扣计请求尝试。无效描述符已在写入前统一拒绝。
	for _, group := range groups {
		outcome, err := s.limiter.allowRequests(ctx, group.subject, group.rules)
		if err != nil {
			s.logger.ErrorContext(ctx, "policy RLS Redis operation failed", "err", err,
				"namespace", group.subject.namespace, "route", group.subject.id)

			return nil, status.Error(codes.Unavailable, "rate limit backend unavailable")
		}

		retryAfter = max(retryAfter, outcome.retryAfter)
		for i, result := range outcome.results {
			index := group.indexes[i]
			item := group.rules[i]
			response.Statuses[index] = descriptorStatus(item, result)
			if !result.allowed && index < firstDenied {
				firstDenied = index
				deniedRoute = group.subject.namespace + "/" + group.subject.id
				deniedRule = item.name
			}
		}
	}

	if firstDenied < len(response.Statuses) {
		response.OverallCode = envoyrls.RateLimitResponse_OVER_LIMIT
		response.ResponseHeadersToAdd = []*corepb.HeaderValue{{Key: "content-type", Value: "application/json"}}
		if seconds, ok := retryAfterSeconds(retryAfter); ok {
			response.ResponseHeadersToAdd = append(response.ResponseHeadersToAdd,
				&corepb.HeaderValue{Key: "retry-after", Value: seconds})
		}

		response.RawBody = []byte(overLimitBody)
		response.DynamicMetadata = &structpb.Struct{Fields: map[string]*structpb.Value{
			"decision": structpb.NewStringValue("over_limit"),
			"rule":     structpb.NewStringValue(deniedRule),
			"route":    structpb.NewStringValue(deniedRoute),
		}}
	}

	return response, nil
}

func retryAfterSeconds(retryAfter time.Duration) (string, bool) {
	if retryAfter <= 0 {
		return "", false
	}

	seconds := int64((retryAfter + time.Second - 1) / time.Second)

	return strconv.FormatInt(seconds, 10), true
}

func descriptorStatus(item rule, result ruleResult) *envoyrls.RateLimitResponse_DescriptorStatus {
	code := envoyrls.RateLimitResponse_OK
	if !result.allowed {
		code = envoyrls.RateLimitResponse_OVER_LIMIT
	}

	unit := envoyrls.RateLimitResponse_RateLimit_SECOND
	if item.window == windowMinute {
		unit = envoyrls.RateLimitResponse_RateLimit_MINUTE
	}

	// Envoy 的状态字段使用 uint32，Redis 仍按完整阈值判定。
	return &envoyrls.RateLimitResponse_DescriptorStatus{
		Code: code,
		CurrentLimit: &envoyrls.RateLimitResponse_RateLimit{
			Name: item.name, RequestsPerUnit: uint32(min(item.limit, math.MaxUint32)), Unit: unit,
		},
		LimitRemaining:     uint32(min(result.remaining, math.MaxUint32)),
		DurationUntilReset: durationpb.New(result.resetAfter),
	}
}
