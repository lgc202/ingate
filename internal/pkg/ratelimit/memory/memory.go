// Package memory 提供进程内两阶段限流与 Token 预扣结算实现，供单机、本地有界降级与测试使用。
package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
)

const (
	defaultLeaseTTL = 3 * time.Minute
	defaultDedupTTL = 10 * time.Minute
)

var _ ratelimit.Limiter = (*Limiter)(nil)

type counterBucket struct {
	used      int64
	expiresAt time.Time
}

type leaseRecord struct {
	buckets   []string
	reserved  int64
	expiresAt time.Time
}

// Limiter 使用进程内并发安全状态实现两阶段限流与 Token 预扣结算。
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*counterBucket
	leases  map[string]leaseRecord
	settled map[string]time.Time
	now     func() time.Time
}

// New 构造进程内限流与配额状态机。
func New() *Limiter {
	return NewWithClock(time.Now)
}

// NewWithClock 使用指定时钟函数构造进程内限流与配额状态机。
func NewWithClock(now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}

	return &Limiter{
		buckets: make(map[string]*counterBucket),
		leases:  make(map[string]leaseRecord),
		settled: make(map[string]time.Time),
		now:     now,
	}
}

// Allow 在单把互斥锁内原子校验全部请求规则与 Token 规则，通过后扣减请求数并预扣 Token。
func (l *Limiter) Allow(ctx context.Context, req ratelimit.CheckRequest) (ratelimit.Decision, error) {
	if err := ctx.Err(); err != nil {
		return ratelimit.Decision{}, err
	}

	if err := ratelimit.ValidateCheckRequest(req); err != nil {
		return ratelimit.Decision{}, err
	}

	now := l.now().UTC()
	hits := req.Hits
	if hits == 0 && len(req.Rules) > 0 {
		hits = 1
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.evictExpiredLocked(now)

	minRemaining := int64(-1)
	for _, r := range req.Rules {
		start, end := ratelimit.WindowBounds(now, r.Window)
		key := ratelimit.BucketKey("req", req.Subject, r.Name, start)
		used := l.bucketUsedLocked(key, now)
		if used+hits > r.Limit {
			return ratelimit.Decision{
				Allowed:    false,
				Remaining:  max(r.Limit-used, 0),
				RetryAfter: max(end.Sub(now), time.Millisecond),
				AdmittedAt: now,
				FailedRule: r.Name,
			}, nil
		}

		rem := r.Limit - (used + hits)
		if minRemaining < 0 || rem < minRemaining {
			minRemaining = rem
		}
	}

	tokenKeys := make([]string, 0, len(req.TokenRules))
	for _, r := range req.TokenRules {
		start, end := ratelimit.WindowBounds(now, r.Window)
		key := ratelimit.BucketKey("tok", req.Subject, r.Name, start)
		used := l.bucketUsedLocked(key, now)
		if used+req.TokenReserve > r.Limit {
			return ratelimit.Decision{
				Allowed:    false,
				Remaining:  max(r.Limit-used, 0),
				RetryAfter: max(end.Sub(now), time.Millisecond),
				AdmittedAt: now,
				FailedRule: r.Name,
			}, nil
		}

		tokenKeys = append(tokenKeys, key)
		rem := r.Limit - (used + req.TokenReserve)
		if minRemaining < 0 || rem < minRemaining {
			minRemaining = rem
		}
	}

	for _, r := range req.Rules {
		start, end := ratelimit.WindowBounds(now, r.Window)
		key := ratelimit.BucketKey("req", req.Subject, r.Name, start)
		l.addBucketLocked(key, hits, end)
	}

	if req.TokenReserve > 0 {
		for i, r := range req.TokenRules {
			_, end := ratelimit.WindowBounds(now, r.Window)
			l.addBucketLocked(tokenKeys[i], req.TokenReserve, end)
		}

		if req.LeaseID != "" {
			leaseTTL := req.LeaseTTL
			if leaseTTL <= 0 {
				leaseTTL = defaultLeaseTTL
			}

			l.leases[leaseKey(req.Subject, req.LeaseID)] = leaseRecord{
				buckets:   tokenKeys,
				reserved:  req.TokenReserve,
				expiresAt: now.Add(leaseTTL),
			}
		}
	}

	if minRemaining < 0 {
		minRemaining = 0
	}

	return ratelimit.Decision{
		Allowed:    true,
		Remaining:  minRemaining,
		AdmittedAt: now,
		Reserved:   req.TokenReserve,
	}, nil
}

// Reconcile 按 EventID 幂等结算实际 Token 与预扣 Token 的差值（多退少补），并释放租约。
func (l *Limiter) Reconcile(ctx context.Context, req ratelimit.ReconcileRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := ratelimit.ValidateReconcileRequest(req); err != nil {
		return err
	}

	now := l.now().UTC()
	admittedAt := req.AdmittedAt.UTC()
	if admittedAt.IsZero() {
		admittedAt = now
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.evictExpiredLocked(now)

	dedup := dedupKey(req.Subject, req.EventID)
	if exp, exists := l.settled[dedup]; exists && now.Before(exp) {
		return nil
	}

	l.settled[dedup] = now.Add(defaultDedupTTL)
	lKey := leaseKey(req.Subject, req.EventID)
	_, leaseActive := l.leases[lKey]
	delete(l.leases, lKey)

	delta := req.ActualTokens - req.ReservedTokens
	if req.ReservedTokens > 0 && !leaseActive {
		// 租约已过期并释放过预扣额度时，按全量 ActualTokens 补记，避免漏计。
		delta = req.ActualTokens
	}

	for _, r := range req.TokenRules {
		start, end := ratelimit.WindowBounds(admittedAt, r.Window)
		key := ratelimit.BucketKey("tok", req.Subject, r.Name, start)
		l.addBucketLocked(key, delta, end)
	}

	return nil
}

func (l *Limiter) bucketUsedLocked(key string, now time.Time) int64 {
	b, ok := l.buckets[key]
	if !ok || !now.Before(b.expiresAt) {
		return 0
	}

	return b.used
}

func (l *Limiter) addBucketLocked(key string, delta int64, expiresAt time.Time) {
	b, ok := l.buckets[key]
	if !ok {
		b = &counterBucket{expiresAt: expiresAt}
		l.buckets[key] = b
	}

	b.used = max(b.used+delta, 0)
	if expiresAt.After(b.expiresAt) {
		b.expiresAt = expiresAt
	}
}

func (l *Limiter) evictExpiredLocked(now time.Time) {
	for key, b := range l.buckets {
		if !now.Before(b.expiresAt) {
			delete(l.buckets, key)
		}
	}

	for key, lease := range l.leases {
		if !now.Before(lease.expiresAt) {
			for _, bucketKey := range lease.buckets {
				if b, ok := l.buckets[bucketKey]; ok {
					b.used = max(b.used-lease.reserved, 0)
				}
			}

			delete(l.leases, key)
		}
	}

	for key, exp := range l.settled {
		if !now.Before(exp) {
			delete(l.settled, key)
		}
	}
}

func leaseKey(subject, leaseID string) string {
	return fmt.Sprintf("ingate:rl:v2:{%s}:lease:%s", subject, leaseID)
}

func dedupKey(subject, eventID string) string {
	return fmt.Sprintf("ingate:rl:v2:{%s}:settled:%s", subject, eventID)
}
