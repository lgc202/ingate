package snapshot

import (
	"net"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

// AccountRule 是编译到 EdgeSnapshot 的只读账号识别与登录态定向采样规则。
type AccountRule struct {
	Namespace         string
	Name              string
	Host              string
	LoginPath         string
	PrincipalSource   gateway.PrincipalSource
	ExtractorKey      string
	LoginAccountField string
	SessionCookieName string
	SessionHeaderName string
	SessionJSONField  string
	SessionTTL        time.Duration
	FailClosed        bool
	RateLimit         *RateLimit
	Enabled           bool
}

// BlockedAccount 是编译到 EdgeSnapshot 的只读独立账号封禁条目。
type BlockedAccount struct {
	Namespace string
	Principal string
	Reason    string
	ExpiresAt time.Time
}

// HTTPRoutePolicy 是编译到 EdgeSnapshot 的只读普通 HTTP 路由限流策略。
type HTTPRoutePolicy struct {
	Namespace string
	RouteName string
	RateLimit *RateLimit
}

type accountRuleKey struct {
	namespace string
	host      string
}

type blockedAccountKey struct {
	namespace string
	principal string
}

type httpRoutePolicyKey struct {
	namespace string
	routeName string
}

// MatchAccountRule 按命名空间与请求 Host 查找启用的账号识别规则（自动剥离端口号并支持通配回退）。
func (s *Snapshot) MatchAccountRule(namespace, host string) (AccountRule, bool) {
	if s == nil || len(s.accountRules) == 0 {
		return AccountRule{}, false
	}

	cleanHost := stripHostPort(host)
	if cleanHost == "" {
		return AccountRule{}, false
	}

	if rule, ok := s.accountRules[accountRuleKey{namespace: namespace, host: cleanHost}]; ok && rule.Enabled {
		return rule, true
	}

	if rule, ok := s.accountRules[accountRuleKey{namespace: namespace, host: "*"}]; ok && rule.Enabled {
		return rule, true
	}

	return AccountRule{}, false
}

// IsAccountBlocked 判断指定命名空间下的业务账号在当前时刻是否处于封禁状态（自动忽略已过期条目）。
func (s *Snapshot) IsAccountBlocked(namespace, principal string, now time.Time) bool {
	if s == nil || len(s.blockedAccounts) == 0 || principal == "" {
		return false
	}

	entry, ok := s.blockedAccounts[blockedAccountKey{namespace: namespace, principal: principal}]
	if !ok {
		return false
	}

	if !entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt) {
		return false
	}

	return true
}

// LookupHTTPRoutePolicy 按可信命名空间与路由名查找普通 HTTP 路由的限流策略。
func (s *Snapshot) LookupHTTPRoutePolicy(namespace, routeName string) (HTTPRoutePolicy, bool) {
	if s == nil || len(s.httpRoutePolicies) == 0 || routeName == "" {
		return HTTPRoutePolicy{}, false
	}

	pol, ok := s.httpRoutePolicies[httpRoutePolicyKey{namespace: namespace, routeName: routeName}]
	if !ok || pol.RateLimit == nil {
		return HTTPRoutePolicy{}, false
	}

	return pol, true
}

func addAccountRule(dst map[accountRuleKey]AccountRule, pb *aidataplanev1.AccountRule) {
	if pb == nil || !pb.GetEnabled() {
		return
	}

	ttl := time.Duration(pb.GetSessionTtlSeconds()) * time.Second
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}

	host := stripHostPort(pb.GetHost())
	dst[accountRuleKey{namespace: pb.GetNamespace(), host: host}] = AccountRule{
		Namespace:         pb.GetNamespace(),
		Name:              pb.GetName(),
		Host:              host,
		LoginPath:         pb.GetLoginPath(),
		PrincipalSource:   gateway.PrincipalSource(pb.GetPrincipalSource()),
		ExtractorKey:      pb.GetExtractorKey(),
		LoginAccountField: pb.GetLoginAccountField(),
		SessionCookieName: pb.GetSessionCookieName(),
		SessionHeaderName: pb.GetSessionHeaderName(),
		SessionJSONField:  pb.GetSessionJsonField(),
		SessionTTL:        ttl,
		FailClosed:        pb.GetFailClosed(),
		RateLimit:         compileRateLimit(pb.GetRateLimit()),
		Enabled:           pb.GetEnabled(),
	}
}

func addBlockedAccount(dst map[blockedAccountKey]BlockedAccount, pb *aidataplanev1.BlockedAccount) {
	if pb == nil {
		return
	}

	principal := strings.TrimSpace(pb.GetPrincipal())
	if principal == "" {
		return
	}

	var expiresAt time.Time
	if pb.GetExpiresAt() != nil {
		expiresAt = pb.GetExpiresAt().AsTime().UTC()
	}

	dst[blockedAccountKey{namespace: pb.GetNamespace(), principal: principal}] = BlockedAccount{
		Namespace: pb.GetNamespace(),
		Principal: principal,
		Reason:    pb.GetReason(),
		ExpiresAt: expiresAt,
	}
}

func addHTTPRoutePolicy(dst map[httpRoutePolicyKey]HTTPRoutePolicy, pb *aidataplanev1.HTTPRoutePolicy) {
	if pb == nil || pb.GetRouteName() == "" {
		return
	}

	compiled := compileRateLimit(pb.GetRateLimit())
	if compiled == nil {
		return
	}

	dst[httpRoutePolicyKey{namespace: pb.GetNamespace(), routeName: pb.GetRouteName()}] = HTTPRoutePolicy{
		Namespace: pb.GetNamespace(),
		RouteName: pb.GetRouteName(),
		RateLimit: compiled,
	}
}

func stripHostPort(host string) string {
	trimmed := strings.ToLower(strings.TrimSpace(host))
	if trimmed == "" || trimmed == "*" {
		return trimmed
	}

	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		return h
	}

	return trimmed
}
