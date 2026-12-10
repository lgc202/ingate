// Package rls 将 Envoy HTTP 限流描述符转换成同主体的 Redis 判定。
package rls

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"time"

	corepb "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
)

const overLimitBody = `{"code":"RATE_LIMIT_EXCEEDED","message":"too many requests"}`

// Engine 判定同一预算主体的一组规则，结果顺序与规则顺序一致。
type Engine interface {
	AllowRequests(context.Context, ratelimit.Subject, []ratelimit.Rule) (ratelimit.Decision, error)
}

// Server 实现 Envoy v3 RateLimitService。
type Server struct {
	envoyrls.UnimplementedRateLimitServiceServer

	engine Engine
	logger *slog.Logger
	active chan struct{}
}

// New 创建有独立非阻塞并发预算的 RLS 服务。
func New(engine Engine, logger *slog.Logger, maxConcurrent uint32) *Server {
	return &Server{engine: engine, logger: logger, active: make(chan struct{}, maxConcurrent)}
}

// ShouldRateLimit 按主体判定全部描述符，并按原请求顺序返回状态。
func (s *Server) ShouldRateLimit(ctx context.Context, req *envoyrls.RateLimitRequest) (*envoyrls.RateLimitResponse, error) {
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
		decision, err := s.engine.AllowRequests(ctx, group.subject, group.rules)
		if err != nil {
			s.logger.ErrorContext(ctx, "policy RLS Redis operation failed", "err", err,
				"namespace", group.subject.Namespace, "route", group.subject.ID)

			return nil, status.Error(codes.Unavailable, "rate limit backend unavailable")
		}

		retryAfter = max(retryAfter, decision.RetryAfter)
		for i, result := range decision.Results {
			index := group.indexes[i]
			rule := group.rules[i]
			response.Statuses[index] = descriptorStatus(rule, result)
			if !result.Allowed && index < firstDenied {
				firstDenied = index
				deniedRoute = group.subject.Namespace + "/" + group.subject.ID
				deniedRule = rule.Name
			}
		}
	}

	if firstDenied < len(response.Statuses) {
		response.OverallCode = envoyrls.RateLimitResponse_OVER_LIMIT
		response.ResponseHeadersToAdd = []*corepb.HeaderValue{{Key: "content-type", Value: "application/json"}}
		if retryAfter > 0 {
			seconds := int64((retryAfter-1)/time.Second) + 1
			response.ResponseHeadersToAdd = append(response.ResponseHeadersToAdd,
				&corepb.HeaderValue{Key: "retry-after", Value: strconv.FormatInt(seconds, 10)})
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

func descriptorStatus(rule ratelimit.Rule, result ratelimit.RuleResult) *envoyrls.RateLimitResponse_DescriptorStatus {
	code := envoyrls.RateLimitResponse_OK
	if !result.Allowed {
		code = envoyrls.RateLimitResponse_OVER_LIMIT
	}

	unit := envoyrls.RateLimitResponse_RateLimit_SECOND
	if rule.Window == ratelimit.WindowMinute {
		unit = envoyrls.RateLimitResponse_RateLimit_MINUTE
	}

	// Envoy 的状态字段使用 uint32，Redis 仍按完整阈值判定。
	return &envoyrls.RateLimitResponse_DescriptorStatus{
		Code: code,
		CurrentLimit: &envoyrls.RateLimitResponse_RateLimit{
			Name: rule.Name, RequestsPerUnit: uint32(min(rule.Limit, math.MaxUint32)), Unit: unit,
		},
		LimitRemaining:     uint32(min(result.Remaining, math.MaxUint32)),
		DurationUntilReset: durationpb.New(result.ResetAfter),
	}
}
