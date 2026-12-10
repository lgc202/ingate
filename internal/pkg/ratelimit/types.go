package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/lgc202/ingate/internal/pkg/ratelimit/descriptor"
)

const (
	// MaxRules 是每个主体最多允许同时判定的规则数。
	MaxRules = 8
	// MaxLimit 是规则支持的最大额度。
	MaxLimit = 1_000_000_000_000
)

// Scope 区分计数主体类型。
type Scope string

const ScopeHTTPRoute Scope = descriptor.ScopeHTTPRoute

// Subject 标识共享计数的 HTTPRoute。ID 是路由名。
type Subject struct {
	Scope     Scope
	Namespace string
	ID        string
}

// Window 指定 GCRA 的速率周期。
type Window string

const (
	WindowSecond Window = "second"
	WindowMinute Window = "minute"
)

// Rule 是一条稳定命名的请求额度规则，Hits 是本次请求要消耗的数量。
type Rule struct {
	Name   string
	Window Window
	Limit  int64
	Hits   int64
}

// Decision 保存同一主体的判定，Results 顺序与输入规则一致。
type Decision struct {
	Allowed         bool
	FirstDeniedRule string
	RetryAfter      time.Duration
	Results         []RuleResult
}

// RuleResult 保存规则判定、瞬时可用额度和恢复到满额所需的时间。
type RuleResult struct {
	Allowed    bool
	Remaining  int64
	ResetAfter time.Duration
}

// Validate 校验主体类型和组成 Redis 键的标识。
func (s Subject) Validate() error {
	if s.Scope != ScopeHTTPRoute {
		return errors.New("invalid rate limit scope")
	}

	if !validKeyPart(s.Namespace, 63) {
		return errors.New("invalid rate limit namespace")
	}

	if !validKeyPart(s.ID, 253) {
		return errors.New("invalid rate limit subject id")
	}

	return nil
}

func (s Subject) hashTag() string {
	return "r:" + s.Namespace + ":" + string(s.Scope) + ":" + s.ID
}

// ValidateRules 校验同一主体的规则集合。规则名与周期各自唯一。
func ValidateRules(rules []Rule) error {
	if len(rules) == 0 || len(rules) > MaxRules {
		return fmt.Errorf("rate limit rules must contain 1 to %d entries", MaxRules)
	}

	names := make(map[string]bool, len(rules))
	windows := make(map[Window]bool, len(rules))
	for i, rule := range rules {
		if err := rule.validate(); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}

		if names[rule.Name] || windows[rule.Window] {
			return fmt.Errorf("rule %d has a duplicate name or window", i+1)
		}

		names[rule.Name], windows[rule.Window] = true, true
	}

	return nil
}

func (r Rule) validate() error {
	if !validKeyPart(r.Name, 32) {
		return errors.New("invalid rate limit rule name")
	}

	if r.Window != WindowSecond && r.Window != WindowMinute {
		return errors.New("invalid rate limit window")
	}

	if r.Limit < 1 || r.Limit > min(int64(MaxLimit), math.MaxInt) || r.Hits < 1 || r.Hits > math.MaxInt {
		return errors.New("invalid rate limit limit or hits")
	}

	return nil
}

func validKeyPart(value string, maxBytes int) bool {
	return len(value) > 0 && len(value) <= maxBytes && !strings.ContainsFunc(value, func(r rune) bool {
		return r == ':' || r == '{' || r == '}' || unicode.IsSpace(r)
	})
}
