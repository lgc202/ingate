// Package bridge 实现 ai 角色通过本机 UDS/bufconn gRPC 调用 edge 角色的限流与日志上报桥接。
// 本包严禁导入 dataplane/edge 或任何存储驱动，确保单机 --role=all 与生产双容器行为 100% 同构。
package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

const (
	// DefaultTimeout 是单次策略准入检查的默认超时。
	DefaultTimeout       = 50 * time.Millisecond
	defaultRecordTimeout = 500 * time.Millisecond
	defaultLeaseTTL      = 3 * time.Minute
	retryQueueSize       = 2048

	// ScopeModelRoute 表示模型路由级限流主体。
	ScopeModelRoute = policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE
	// ScopeMCPRoute 表示 MCP 路由级限流主体。
	ScopeMCPRoute = policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE
)

// TokenUsageBilling 携带与 Token 结算同批发送的 FinOps 模型计费上下文。
type TokenUsageBilling struct {
	Namespace         string
	ConsumerName      string
	Provider          string
	Model             string
	InputTokens       int64
	CachedInputTokens int64
	OutputTokens      int64
}

// Decision 表示单次限流检查与可选 Token 预扣的裁决结果。
type Decision struct {
	Allowed        bool
	Unavailable    bool
	RetryAfter     time.Duration
	AdmittedAt     time.Time
	ReservedTokens int64
	Degraded       bool
	DeniedRule     string
	DeniedScope    policyv1.LimitScope
	Err            error
}

// Client 通过 UDS gRPC 连接 edge-sync.sock 的 RateLimitService，支持两阶段预扣与断连强结算重试队列。
type Client struct {
	service policyv1.RateLimitServiceClient
	timeout time.Duration
	logger  *slog.Logger
	retryCh chan *policyv1.RecordTokensRequest
}

// DialPolicy 建立到 edge-sync.sock 的 gRPC 连接并返回连接句柄供组合根统一关闭。
func DialPolicy(socket string, timeout time.Duration, logger *slog.Logger) (*Client, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(
		"unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create edge policy gRPC client: %w", err)
	}

	return NewClient(policyv1.NewRateLimitServiceClient(conn), timeout, logger), conn, nil
}

// NewClient 使用调用方提供的 RateLimitServiceClient 构造桥接客户端。
func NewClient(service policyv1.RateLimitServiceClient, timeout time.Duration, logger *slog.Logger) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Client{
		service: service,
		timeout: timeout,
		logger:  logger,
		retryCh: make(chan *policyv1.RecordTokensRequest, retryQueueSize),
	}
}

// RetryAfterHeader 将正等待时间向上取整为至少 1 秒的 Retry-After 头值。
func RetryAfterHeader(d time.Duration) string {
	if d <= 0 {
		return ""
	}

	seconds := int64((d + time.Second - 1) / time.Second)

	return strconv.FormatInt(seconds, 10)
}

// Run 后台异步重放因 UDS 瞬断进入有界重试队列的 Token 结算请求，实现 serve.Runner。
func (c *Client) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			c.drainRetries(context.WithoutCancel(ctx))
			return nil
		case <-ticker.C:
			c.drainRetries(ctx)
		}
	}
}

// Check 联合检查路由级与调用方级限流规则（支持单次 RPC 无预扣场景）。
func (c *Client) Check(ctx context.Context, scope policyv1.LimitScope, target snapshot.RateLimitContext) Decision {
	return c.CheckWithReserve(ctx, scope, target, 0, "")
}

// CheckWithReserve 联合执行 RPM + TPM 准入检查，并按 leaseID 原子预扣 tokenReserve。
func (c *Client) CheckWithReserve(
	ctx context.Context,
	scope policyv1.LimitScope,
	target snapshot.RateLimitContext,
	tokenReserve int64,
	leaseID string,
) Decision {
	targets, failClosed := buildTargets(scope, target)
	if len(targets) == 0 && target.ConsumerName == "" {
		return Decision{Allowed: true, AdmittedAt: time.Now().UTC()}
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req := &policyv1.CheckLimitsRequest{
		Targets:      targets,
		TokenReserve: max(tokenReserve, 0),
		LeaseId:      leaseID,
		LeaseTtl:     durationpb.New(defaultLeaseTTL),
		Namespace:    target.Namespace,
		ConsumerName: target.ConsumerName,
	}
	reply, err := c.service.CheckLimits(callCtx, req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Decision{Err: ctxErr}
		}

		c.logger.WarnContext(ctx, "edge policy check failed",
			"code", status.Code(err).String(),
			"scope", scope.String(),
			"namespace", target.Namespace,
			"route", target.RouteName,
			"fail_closed", failClosed,
		)
		if failClosed {
			return Decision{Unavailable: true}
		}

		return Decision{Allowed: true, AdmittedAt: time.Now().UTC(), Degraded: true}
	}

	admittedAt := time.Now().UTC()
	if reply.GetAdmittedAt() != nil {
		admittedAt = reply.GetAdmittedAt().AsTime().UTC()
	}

	if reply.GetAllowed() {
		return Decision{
			Allowed:        true,
			AdmittedAt:     admittedAt,
			ReservedTokens: reply.GetReservedTokens(),
			Degraded:       reply.GetDegraded(),
		}
	}

	return Decision{
		Allowed:     false,
		RetryAfter:  reply.GetRetryAfter().AsDuration(),
		AdmittedAt:  admittedAt,
		Degraded:    reply.GetDegraded(),
		DeniedRule:  reply.GetDeniedRule(),
		DeniedScope: reply.GetDeniedScope(),
	}
}

// RecordTokens 在响应完成或客户端中途断连后，以 context.WithoutCancel 幂等结算 Token 差值。
func (c *Client) RecordTokens(ctx context.Context, eventID string, admittedAt time.Time, tokens int64, target snapshot.RateLimitContext) {
	c.ReconcileTokens(ctx, eventID, admittedAt, tokens, 0, target)
}

// ReconcileTokens 按多退少补语义幂等结算实际 Token 与预扣 Token 差值；若 UDS 瞬断则进入有界重试队列。
func (c *Client) ReconcileTokens(
	ctx context.Context,
	eventID string,
	admittedAt time.Time,
	actualTokens, reservedTokens int64,
	target snapshot.RateLimitContext,
) {
	c.ReconcileUsage(ctx, eventID, admittedAt, actualTokens, reservedTokens, target, TokenUsageBilling{})
}

// ReconcileUsage 在单次 RPC 内同时完成 Token 预扣结算与 FinOps 月度预算扣费；若 UDS 瞬断则进入有界重试队列。
func (c *Client) ReconcileUsage(
	ctx context.Context,
	eventID string,
	admittedAt time.Time,
	actualTokens, reservedTokens int64,
	target snapshot.RateLimitContext,
	billing TokenUsageBilling,
) {
	targets := buildTokenTargets(target)
	hasBilling := billing.ConsumerName != "" && billing.Model != ""
	if (len(targets) == 0 && !hasBilling) || eventID == "" {
		return
	}

	req := &policyv1.RecordTokensRequest{
		EventId:           eventID,
		AdmittedAt:        timestamppb.New(admittedAt.UTC()),
		Tokens:            max(actualTokens, 0),
		ReservedTokens:    max(reservedTokens, 0),
		Targets:           targets,
		Namespace:         billing.Namespace,
		ConsumerName:      billing.ConsumerName,
		Provider:          billing.Provider,
		Model:             billing.Model,
		InputTokens:       max(billing.InputTokens, 0),
		CachedInputTokens: max(billing.CachedInputTokens, 0),
		OutputTokens:      max(billing.OutputTokens, 0),
	}

	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(c.timeout, defaultRecordTimeout))
	defer cancel()

	if _, err := c.service.RecordTokens(callCtx, req); err != nil {
		c.logger.WarnContext(callCtx, "reconcile model token usage failed; queueing bounded retry",
			"code", status.Code(err).String(),
			"namespace", target.Namespace,
			"route", target.RouteName,
			"actual", actualTokens,
			"reserved", reservedTokens,
		)

		select {
		case c.retryCh <- req:
		default:
			c.logger.Warn("token reconcile retry queue full; dropping settlement", "event_id", eventID)
		}
	}
}

func (c *Client) drainRetries(ctx context.Context) {
	for range len(c.retryCh) {
		select {
		case req := <-c.retryCh:
			callCtx, cancel := context.WithTimeout(ctx, max(c.timeout, defaultRecordTimeout))
			_, err := c.service.RecordTokens(callCtx, req)
			cancel()
			if err != nil {
				select {
				case c.retryCh <- req:
				default:
				}

				return
			}
		default:
			return
		}
	}
}

func buildTargets(scope policyv1.LimitScope, target snapshot.RateLimitContext) ([]*policyv1.LimitTarget, bool) {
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

func buildTokenTargets(target snapshot.RateLimitContext) []*policyv1.TokenTarget {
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

func toProtoRules(rules []snapshot.RateLimitRule, allowTokens bool) []*policyv1.LimitRule {
	out := make([]*policyv1.LimitRule, 0, len(rules))
	for _, r := range rules {
		if r.Metric == snapshot.RateLimitMetricTokens && !allowTokens {
			continue
		}

		metric := policyv1.LimitMetric_LIMIT_METRIC_REQUESTS
		hits := int64(1)
		if r.Metric == snapshot.RateLimitMetricTokens {
			metric = policyv1.LimitMetric_LIMIT_METRIC_TOKENS
			hits = 0
		}

		out = append(out, &policyv1.LimitRule{
			Name:   r.Name,
			Window: toProtoWindow(r.Window),
			Limit:  r.Limit,
			Hits:   hits,
			Metric: metric,
		})
	}

	return out
}

func toProtoTokenRules(rules []snapshot.RateLimitRule) []*policyv1.TokenRule {
	var out []*policyv1.TokenRule
	for _, r := range rules {
		if r.Metric != snapshot.RateLimitMetricTokens {
			continue
		}

		if r.Window != snapshot.RateLimitWindowMinute && r.Window != snapshot.RateLimitWindowDay {
			continue
		}

		out = append(out, &policyv1.TokenRule{
			Name:   r.Name,
			Window: toProtoWindow(r.Window),
		})
	}

	return out
}

func toProtoWindow(w snapshot.RateLimitWindow) policyv1.LimitWindow {
	switch w {
	case snapshot.RateLimitWindowSecond:
		return policyv1.LimitWindow_LIMIT_WINDOW_SECOND
	case snapshot.RateLimitWindowDay:
		return policyv1.LimitWindow_LIMIT_WINDOW_DAY
	default:
		return policyv1.LimitWindow_LIMIT_WINDOW_MINUTE
	}
}
