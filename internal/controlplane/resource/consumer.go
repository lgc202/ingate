package resource

import (
	"errors"
	"fmt"
	"time"
)

const (
	maxRateLimitRules = 8
	maxRateLimitValue = 1_000_000_000_000
)

// FailureMode 统一定义限流存储或会话存储不可用时的故障降级策略。
type FailureMode string

const (
	FailureModeFailOpen   FailureMode = "fail_open"
	FailureModeFailClosed FailureMode = "fail_closed"
)

// Consumer 标识同一命名空间内的下游调用方；仅 Consumer 保留 UID 以隔离同名重建后的配额桶。
type Consumer struct {
	Meta        ResourceMeta     `json:"meta"`
	UID         string           `json:"uid,omitempty"`
	DisplayName string           `json:"displayName"`
	RateLimit   *RateLimitConfig `json:"rateLimit,omitempty"`
}

// ConsumerKey 保存下游调用方的密钥哈希与凭证启停状态。
type ConsumerKey struct {
	Meta        ResourceMeta `json:"meta"`
	DisplayName string       `json:"displayName"`
	Consumer    string       `json:"consumer"`
	KeyPrefix   string       `json:"keyPrefix"`
	KeyHash     string       `json:"keyHash"`
	Enabled     bool         `json:"enabled"`
	ExpiresAt   *time.Time   `json:"expiresAt,omitempty"`
}

// RateLimitMetric 表示限流计量维度。
type RateLimitMetric string

const (
	RateLimitMetricRequests RateLimitMetric = "requests"
	RateLimitMetricTokens   RateLimitMetric = "tokens"
)

// RateLimitWindow 表示固定计数窗口。
type RateLimitWindow string

const (
	RateLimitWindowSecond RateLimitWindow = "second"
	RateLimitWindowMinute RateLimitWindow = "minute"
	RateLimitWindowDay    RateLimitWindow = "day"
)

// RateLimitConfig 定义路由、调用方或账号的限流策略。
type RateLimitConfig struct {
	FailureMode FailureMode     `json:"failureMode,omitempty"`
	Rules       []RateLimitRule `json:"rules"`
}

// RateLimitRule 表示单条限流或配额规则。
type RateLimitRule struct {
	Name   string          `json:"name"`
	Metric RateLimitMetric `json:"metric"`
	Window RateLimitWindow `json:"window"`
	Limit  int64           `json:"limit"`
}

// ValidateConsumer 校验 Consumer 名称与限流配置。
func ValidateConsumer(c *Consumer) error {
	if c == nil {
		return errors.New("consumer is required")
	}

	if err := ValidateDNS1123Label(c.Meta.Namespace); err != nil {
		return fmt.Errorf("consumer namespace: %w", err)
	}

	if err := ValidateDNS1123Label(c.Meta.Name); err != nil {
		return fmt.Errorf("consumer name: %w", err)
	}

	if c.DisplayName == "" {
		return errors.New("consumer displayName is required")
	}

	return ValidateRateLimit(c.RateLimit, true)
}

// ValidateConsumerKey 校验 ConsumerKey 的命名、调用方引用与密钥哈希。
func ValidateConsumerKey(k *ConsumerKey) error {
	if k == nil {
		return errors.New("consumer key is required")
	}

	if err := ValidateDNS1123Label(k.Meta.Namespace); err != nil {
		return fmt.Errorf("consumer key namespace: %w", err)
	}

	if err := ValidateDNS1123Label(k.Meta.Name); err != nil {
		return fmt.Errorf("consumer key name: %w", err)
	}

	if err := ValidateDNS1123Label(k.Consumer); err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	if k.KeyPrefix == "" || len(k.KeyHash) != 64 {
		return errors.New("consumer key requires non-empty keyPrefix and 64-char SHA-256 keyHash")
	}

	return nil
}

// ValidateRateLimit 校验限流规则集合；allowTokens 控制是否允许 tokens 维度规则。
func ValidateRateLimit(cfg *RateLimitConfig, allowTokens bool) error {
	if cfg == nil {
		return nil
	}

	switch cfg.FailureMode {
	case "", FailureModeFailOpen, FailureModeFailClosed:
	default:
		return fmt.Errorf("unsupported rate limit failureMode %q", cfg.FailureMode)
	}

	if len(cfg.Rules) == 0 || len(cfg.Rules) > maxRateLimitRules {
		return fmt.Errorf("rate limit rules must contain 1 to %d entries", maxRateLimitRules)
	}

	seenNames := make(map[string]struct{}, len(cfg.Rules))
	seenDims := make(map[string]struct{}, len(cfg.Rules))
	for i, r := range cfg.Rules {
		if err := ValidateDNS1123Label(r.Name); err != nil {
			return fmt.Errorf("rateLimit.rules[%d].name: %w", i, err)
		}

		if _, dup := seenNames[r.Name]; dup {
			return fmt.Errorf("duplicate rate limit rule name %q", r.Name)
		}

		seenNames[r.Name] = struct{}{}

		switch r.Metric {
		case RateLimitMetricRequests:
			if r.Window != RateLimitWindowSecond && r.Window != RateLimitWindowMinute {
				return fmt.Errorf("request rate limit rule %q only supports second or minute window", r.Name)
			}
		case RateLimitMetricTokens:
			if !allowTokens {
				return fmt.Errorf("token quota rule %q is not supported on this resource", r.Name)
			}

			if r.Window != RateLimitWindowMinute && r.Window != RateLimitWindowDay {
				return fmt.Errorf("token quota rule %q only supports minute or day window", r.Name)
			}
		default:
			return fmt.Errorf("unsupported rate limit metric %q", r.Metric)
		}

		dimKey := string(r.Metric) + ":" + string(r.Window)
		if _, dup := seenDims[dimKey]; dup {
			return fmt.Errorf("duplicate rate limit dimension %s", dimKey)
		}

		seenDims[dimKey] = struct{}{}

		if r.Limit < 1 || r.Limit > maxRateLimitValue {
			return fmt.Errorf("rate limit rule %q limit must be between 1 and %d", r.Name, maxRateLimitValue)
		}
	}

	return nil
}
