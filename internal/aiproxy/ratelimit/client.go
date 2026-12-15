// Package ratelimit 实现 AI Proxy 到本地 policy-server 的请求限流与 Token 配额客户端。
package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/xds"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

const (
	// DefaultTimeout 是未显式配置 policy.timeout 时的单次限流判定超时。
	DefaultTimeout       = 50 * time.Millisecond
	defaultRecordTimeout = 500 * time.Millisecond

	// ScopeModelRoute 表示模型路由级限流主体。
	ScopeModelRoute = policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE
	// ScopeMCPRoute 表示 MCP 路由级限流主体。
	ScopeMCPRoute = policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE
)

// Decision 表示单次限流检查的裁决结果。
// 当 Err 非空时表示调用方上下文已取消或超时，而非策略服务故障。
type Decision struct {
	Allowed     bool
	Unavailable bool
	RetryAfter  time.Duration
	AdmittedAt  time.Time
	DeniedRule  string
	DeniedScope policyv1.LimitScope
	Err         error
}

// Client 通过本机 Unix socket 调用 policy-server 的 RateLimitService。
type Client struct {
	conn    *grpc.ClientConn
	service policyv1.RateLimitServiceClient
	timeout time.Duration
	logger  *slog.Logger
}

// Dial 建立到本地 policy-server Unix socket 的 gRPC 连接；调用方应在停机排空后调用 Close。
func Dial(socket string, timeout time.Duration, logger *slog.Logger) (*Client, error) {
	conn, err := grpc.NewClient(
		"unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("create policy client: %w", err)
	}

	client := NewClient(policyv1.NewRateLimitServiceClient(conn), timeout, logger)
	client.conn = conn

	return client, nil
}

// NewClient 使用调用方提供的 gRPC 客户端创建限流客户端，不管理底层连接。
func NewClient(service policyv1.RateLimitServiceClient, timeout time.Duration, logger *slog.Logger) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	return &Client{
		service: service,
		timeout: timeout,
		logger:  logger,
	}
}

// RetryAfterHeader 将正等待时间向上取整为至少 1 秒的 Retry-After 头值；无正等待时间时返回空串。
func RetryAfterHeader(d time.Duration) string {
	if d <= 0 {
		return ""
	}

	seconds := int64((d + time.Second - 1) / time.Second)

	return strconv.FormatInt(seconds, 10)
}

// Close 关闭由 Dial 建立的底层 gRPC 连接。
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}

	return c.conn.Close()
}

// Check 联合检查路由级与调用方级限流规则（单次 RPC）。
// 无任何生效规则时直接放行；存在多个生效主体时，只要任意主体要求 FailClosed，策略服务故障即拒绝并返回 Unavailable。
func (c *Client) Check(ctx context.Context, scope policyv1.LimitScope, target xds.RateLimitContext) Decision {
	targets, failClosed := buildTargets(scope, target)
	if len(targets) == 0 {
		return Decision{Allowed: true, AdmittedAt: time.Now().UTC()}
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	reply, err := c.service.CheckLimits(callCtx, &policyv1.CheckLimitsRequest{Targets: targets})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Decision{Err: ctxErr}
		}

		c.logger.WarnContext(ctx, "rate limit policy check failed",
			"code", status.Code(err).String(),
			"scope", scope.String(),
			"namespace", target.Namespace,
			"route", target.RouteName,
			"fail_closed", failClosed,
		)
		if failClosed {
			return Decision{Unavailable: true}
		}

		return Decision{Allowed: true, AdmittedAt: time.Now().UTC()}
	}

	admittedAt := time.Now().UTC()
	if reply.GetAdmittedAt() != nil {
		admittedAt = reply.GetAdmittedAt().AsTime().UTC()
	}

	if reply.GetAllowed() {
		return Decision{Allowed: true, AdmittedAt: admittedAt}
	}

	return Decision{
		Allowed:     false,
		RetryAfter:  reply.GetRetryAfter().AsDuration(),
		AdmittedAt:  admittedAt,
		DeniedRule:  reply.GetDeniedRule(),
		DeniedScope: reply.GetDeniedScope(),
	}
}

// RecordTokens 在模型响应结束后使用独立短超时上下文幂等回写实际消耗的 Token 总量。
// 回写失败只记告警日志，不中断已完成响应或影响后续请求处理。
func (c *Client) RecordTokens(ctx context.Context, eventID string, admittedAt time.Time, tokens int64, target xds.RateLimitContext) {
	targets := buildTokenTargets(target)
	if len(targets) == 0 {
		return
	}

	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(c.timeout, defaultRecordTimeout))
	defer cancel()

	_, err := c.service.RecordTokens(callCtx, &policyv1.RecordTokensRequest{
		EventId:    eventID,
		AdmittedAt: timestamppb.New(admittedAt.UTC()),
		Tokens:     tokens,
		Targets:    targets,
	})
	if err != nil {
		c.logger.WarnContext(callCtx, "record model token usage failed",
			"code", status.Code(err).String(),
			"namespace", target.Namespace,
			"route", target.RouteName,
			"tokens", tokens,
		)
	}
}

func buildTargets(scope policyv1.LimitScope, target xds.RateLimitContext) ([]*policyv1.LimitTarget, bool) {
	allowTokens := scope == ScopeModelRoute
	var targets []*policyv1.LimitTarget
	failClosed := false

	if target.RouteLimit != nil {
		if rules := toProtoRules(target.RouteLimit.Rules, allowTokens); len(rules) > 0 {
			failClosed = failClosed || target.RouteLimit.FailClosed
			targets = append(targets, &policyv1.LimitTarget{
				Scope:     scope,
				Namespace: target.Namespace,
				SubjectId: target.RouteName,
				Rules:     rules,
			})
		}
	}

	if target.ConsumerLimit != nil && target.ConsumerUID != "" {
		if rules := toProtoRules(target.ConsumerLimit.Rules, allowTokens); len(rules) > 0 {
			failClosed = failClosed || target.ConsumerLimit.FailClosed
			targets = append(targets, &policyv1.LimitTarget{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
				Namespace: target.Namespace,
				SubjectId: target.ConsumerUID,
				Rules:     rules,
			})
		}
	}

	return targets, failClosed
}

func buildTokenTargets(target xds.RateLimitContext) []*policyv1.TokenTarget {
	var targets []*policyv1.TokenTarget

	if target.RouteLimit != nil {
		if rules := toProtoTokenRules(target.RouteLimit.Rules); len(rules) > 0 {
			targets = append(targets, &policyv1.TokenTarget{
				Scope:     ScopeModelRoute,
				Namespace: target.Namespace,
				SubjectId: target.RouteName,
				Rules:     rules,
			})
		}
	}

	if target.ConsumerLimit != nil && target.ConsumerUID != "" {
		if rules := toProtoTokenRules(target.ConsumerLimit.Rules); len(rules) > 0 {
			targets = append(targets, &policyv1.TokenTarget{
				Scope:     policyv1.LimitScope_LIMIT_SCOPE_CONSUMER,
				Namespace: target.Namespace,
				SubjectId: target.ConsumerUID,
				Rules:     rules,
			})
		}
	}

	return targets
}

func toProtoRules(rules []xds.RateLimitRule, allowTokens bool) []*policyv1.LimitRule {
	out := make([]*policyv1.LimitRule, 0, len(rules))
	for _, item := range rules {
		if item.Metric == xds.RateLimitMetricTokens {
			if !allowTokens {
				continue
			}

			window := policyv1.LimitWindow_LIMIT_WINDOW_MINUTE
			if item.Window == xds.RateLimitWindowDay {
				window = policyv1.LimitWindow_LIMIT_WINDOW_DAY
			}

			out = append(out, &policyv1.LimitRule{
				Name:   item.Name,
				Metric: policyv1.LimitMetric_LIMIT_METRIC_TOKENS,
				Window: window,
				Limit:  item.Limit,
			})
			continue
		}

		window := policyv1.LimitWindow_LIMIT_WINDOW_SECOND
		if item.Window == xds.RateLimitWindowMinute {
			window = policyv1.LimitWindow_LIMIT_WINDOW_MINUTE
		}

		out = append(out, &policyv1.LimitRule{
			Name:   item.Name,
			Metric: policyv1.LimitMetric_LIMIT_METRIC_REQUESTS,
			Window: window,
			Limit:  item.Limit,
			Hits:   1,
		})
	}

	return out
}

func toProtoTokenRules(rules []xds.RateLimitRule) []*policyv1.TokenRule {
	var out []*policyv1.TokenRule
	for _, item := range rules {
		if item.Metric != xds.RateLimitMetricTokens {
			continue
		}

		window := policyv1.LimitWindow_LIMIT_WINDOW_MINUTE
		if item.Window == xds.RateLimitWindowDay {
			window = policyv1.LimitWindow_LIMIT_WINDOW_DAY
		}

		out = append(out, &policyv1.TokenRule{
			Name:   item.Name,
			Window: window,
		})
	}

	return out
}
