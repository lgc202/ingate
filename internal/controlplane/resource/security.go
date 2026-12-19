package resource

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// AccountRule 定义数据面账号识别、登录路由定向采样与按账号限流规则（封禁状态由独立 BlockedAccount 真源管理）。
type AccountRule struct {
	Meta              ResourceMeta            `json:"meta"`
	DisplayName       string                  `json:"displayName"`
	Host              string                  `json:"host"`
	LoginPath         string                  `json:"loginPath,omitempty"`
	PrincipalSource   gateway.PrincipalSource `json:"principalSource"`
	ExtractorKey      string                  `json:"extractorKey"`
	LoginAccountField string                  `json:"loginAccountField,omitempty"`
	SessionCookieName string                  `json:"sessionCookieName,omitempty"`
	SessionHeaderName string                  `json:"sessionHeaderName,omitempty"`
	SessionJSONField  string                  `json:"sessionJsonField,omitempty"`
	SessionTTLSeconds int64                   `json:"sessionTtlSeconds,omitempty"`
	FailureMode       FailureMode             `json:"failureMode,omitempty"`
	RateLimit         *RateLimitConfig        `json:"rateLimit,omitempty"`
	Enabled           bool                    `json:"enabled"`
}

// BlockedAccount 是控制面 configstore 托管的业务账号封禁权威真源，经 Delta ADS 实时下发至 Edge 数据面执行 403 拦截。
type BlockedAccount struct {
	Cluster   string     `json:"cluster,omitempty"`
	Namespace string     `json:"namespace"`
	Principal string     `json:"principal"`
	Reason    string     `json:"reason,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Revision  int64      `json:"revision,omitempty"`
	CreatedAt time.Time  `json:"createdAt,omitempty"`
}

// SetDefaultsAccountRule 补齐账号识别规则的默认会话过期时间、登录字段与降级模式。
func SetDefaultsAccountRule(r *AccountRule) {
	if r == nil {
		return
	}

	if r.SessionTTLSeconds <= 0 {
		r.SessionTTLSeconds = 1800
	}

	if r.FailureMode == "" {
		r.FailureMode = FailureModeFailOpen
	}

	if r.LoginAccountField == "" {
		r.LoginAccountField = "username"
	}

	setDefaultsRateLimit(r.RateLimit)
}

// ValidateAccountRule 校验账号识别规则的结构不变量。
func ValidateAccountRule(r *AccountRule) error {
	if r == nil {
		return errors.New("account rule is required")
	}

	if err := ValidateDNS1123Label(r.Meta.Namespace); err != nil {
		return fmt.Errorf("account rule namespace: %w", err)
	}

	if err := ValidateDNS1123Label(r.Meta.Name); err != nil {
		return fmt.Errorf("account rule name: %w", err)
	}

	if strings.TrimSpace(r.Host) == "" {
		return errors.New("account rule host is required")
	}

	switch r.PrincipalSource {
	case gateway.PrincipalSourceHeader,
		gateway.PrincipalSourceJWTClaim,
		gateway.PrincipalSourceSessionCookie,
		gateway.PrincipalSourceSessionHeader:
	default:
		return fmt.Errorf("unsupported principal source %q", r.PrincipalSource)
	}

	if strings.TrimSpace(r.ExtractorKey) == "" {
		return errors.New("account rule extractorKey is required")
	}

	if r.LoginPath != "" && !strings.HasPrefix(r.LoginPath, "/") {
		return errors.New("account rule loginPath must start with '/'")
	}

	if r.SessionTTLSeconds < 0 {
		return errors.New("account rule sessionTtlSeconds must not be negative")
	}

	switch r.FailureMode {
	case "", FailureModeFailOpen, FailureModeFailClosed:
	default:
		return fmt.Errorf("unsupported failureMode %q", r.FailureMode)
	}

	if r.RateLimit != nil {
		if err := ValidateRateLimit(r.RateLimit, false); err != nil {
			return fmt.Errorf("account rule rateLimit: %w", err)
		}
	}

	return nil
}

// ValidateBlockedAccount 校验账号封禁记录的基础标识。
func ValidateBlockedAccount(b *BlockedAccount) error {
	if b == nil {
		return errors.New("blocked account is required")
	}

	if err := ValidateDNS1123Label(b.Namespace); err != nil {
		return fmt.Errorf("blocked account namespace: %w", err)
	}

	if strings.TrimSpace(b.Principal) == "" {
		return errors.New("blocked account principal is required")
	}

	return nil
}
