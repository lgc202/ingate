package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// AccountRule 描述对外返回的扁平账号识别与登录态绑定规则资源。
type AccountRule struct {
	Namespace         string                    `json:"namespace"`
	Name              string                    `json:"name"`
	DisplayName       string                    `json:"displayName"`
	Host              string                    `json:"host"`
	LoginPath         string                    `json:"loginPath,omitempty"`
	PrincipalSource   gateway.PrincipalSource   `json:"principalSource"`
	ExtractorKey      string                    `json:"extractorKey"`
	LoginAccountField string                    `json:"loginAccountField,omitempty"`
	SessionCookieName string                    `json:"sessionCookieName,omitempty"`
	SessionHeaderName string                    `json:"sessionHeaderName,omitempty"`
	SessionJSONField  string                    `json:"sessionJsonField,omitempty"`
	SessionTTLSeconds int64                     `json:"sessionTtlSeconds,omitempty"`
	FailureMode       resource.FailureMode      `json:"failureMode,omitempty"`
	RateLimit         *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Enabled           bool                      `json:"enabled"`
	Version           int64                     `json:"version"`
	CreatedAt         *time.Time                `json:"createdAt"`
	UpdatedAt         *time.Time                `json:"updatedAt,omitempty"`
}

// CreateAccountRuleRequest 定义创建账号识别规则的请求体。
type CreateAccountRuleRequest struct {
	Name              string                    `json:"name,omitempty"`
	DisplayName       string                    `json:"displayName"`
	Host              string                    `json:"host" binding:"required"`
	LoginPath         string                    `json:"loginPath,omitempty"`
	PrincipalSource   gateway.PrincipalSource   `json:"principalSource" binding:"required"`
	ExtractorKey      string                    `json:"extractorKey" binding:"required"`
	LoginAccountField string                    `json:"loginAccountField,omitempty"`
	SessionCookieName string                    `json:"sessionCookieName,omitempty"`
	SessionHeaderName string                    `json:"sessionHeaderName,omitempty"`
	SessionJSONField  string                    `json:"sessionJsonField,omitempty"`
	SessionTTLSeconds int64                     `json:"sessionTtlSeconds,omitempty"`
	FailureMode       resource.FailureMode      `json:"failureMode,omitempty"`
	RateLimit         *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Enabled           bool                      `json:"enabled"`
}

// UpdateAccountRuleRequest 定义按乐观锁版本更新账号识别规则的请求体。
type UpdateAccountRuleRequest struct {
	Version           int64                     `json:"version" binding:"required,min=1"`
	DisplayName       string                    `json:"displayName"`
	Host              string                    `json:"host" binding:"required"`
	LoginPath         string                    `json:"loginPath,omitempty"`
	PrincipalSource   gateway.PrincipalSource   `json:"principalSource" binding:"required"`
	ExtractorKey      string                    `json:"extractorKey" binding:"required"`
	LoginAccountField string                    `json:"loginAccountField,omitempty"`
	SessionCookieName string                    `json:"sessionCookieName,omitempty"`
	SessionHeaderName string                    `json:"sessionHeaderName,omitempty"`
	SessionJSONField  string                    `json:"sessionJsonField,omitempty"`
	SessionTTLSeconds int64                     `json:"sessionTtlSeconds,omitempty"`
	FailureMode       resource.FailureMode      `json:"failureMode,omitempty"`
	RateLimit         *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Enabled           bool                      `json:"enabled"`
}

// BlockAccountRequest 定义封禁指定业务账号的可选原因与到期时间。
type BlockAccountRequest struct {
	Reason    string     `json:"reason,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// APIAsset 描述对外返回的已发现 API 资产目录条目。
type APIAsset struct {
	Cluster        string    `json:"cluster"`
	Namespace      string    `json:"namespace"`
	Host           string    `json:"host"`
	Method         string    `json:"method"`
	PathTemplate   string    `json:"pathTemplate"`
	SampleCount    int64     `json:"sampleCount"`
	ErrorCount     int64     `json:"errorCount"`
	SuspectedLogin bool      `json:"suspectedLogin"`
	SuggestedRule  string    `json:"suggestedRule,omitempty"`
	FirstSeenAt    time.Time `json:"firstSeenAt"`
	LastSeenAt     time.Time `json:"lastSeenAt"`
}

// AccountProfile 描述对外返回的业务账号流量画像（含实时权威封禁状态）。
type AccountProfile struct {
	Cluster       string    `json:"cluster"`
	Namespace     string    `json:"namespace"`
	Principal     string    `json:"principal"`
	TotalRequests int64     `json:"totalRequests"`
	ErrorRequests int64     `json:"errorRequests"`
	Blocked       bool      `json:"blocked"`
	LastPath      string    `json:"lastPath,omitempty"`
	LastSeenAt    time.Time `json:"lastSeenAt"`
}
