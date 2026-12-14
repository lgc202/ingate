package model

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultCooldown           = 30 * time.Second
	minRetryAfterCooldown     = 1 * time.Second
	maxRetryAfterCooldown     = 60 * time.Second
	consecutiveFailuresToCool = 2
	maxCooldownEntries        = 1024
)

type cooldownKey struct {
	targetName    string
	upstreamModel string
}

type cooldownEntry struct {
	until    time.Time
	failures int
}

// cooldownTracker 记录模型上游的短暂被动冷却状态，用于故障转移后避开持续失败的上游。
type cooldownTracker struct {
	mu      sync.Mutex
	entries map[cooldownKey]cooldownEntry
}

func newCooldownTracker() *cooldownTracker {
	return &cooldownTracker{
		entries: make(map[cooldownKey]cooldownEntry),
	}
}

func (t *cooldownTracker) isCooling(key cooldownKey, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.entries[key]
	if !ok || entry.until.IsZero() {
		return false
	}

	if !now.Before(entry.until) {
		delete(t.entries, key)
		return false
	}

	return true
}

func (t *cooldownTracker) markSuccess(key cooldownKey) {
	t.mu.Lock()
	defer t.mu.Unlock()

	delete(t.entries, key)
}

// markFailure 记录一次上游可切换失败，触发冷却时返回冷却截止时间，否则返回零值。
// 429 立即进入冷却（优先遵循上游 Retry-After）；5xx 与网络错误连续失败达到阈值后进入冷却。
func (t *cooldownTracker) markFailure(key cooldownKey, statusCode int, retryAfter string, now time.Time) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.entries) >= maxCooldownEntries {
		t.evictExpiredLocked(now)
	}

	if statusCode == http.StatusTooManyRequests {
		duration := defaultCooldown
		if parsed, ok := parseRetryAfter(retryAfter, now); ok {
			duration = min(max(parsed, minRetryAfterCooldown), maxRetryAfterCooldown)
		}

		until := now.Add(duration)
		t.entries[key] = cooldownEntry{until: until}

		return until
	}

	entry := t.entries[key]
	if !entry.until.IsZero() && !now.Before(entry.until) {
		entry = cooldownEntry{}
	}

	entry.failures++
	if entry.failures >= consecutiveFailuresToCool {
		until := now.Add(defaultCooldown)
		t.entries[key] = cooldownEntry{until: until}

		return until
	}

	t.entries[key] = entry

	return time.Time{}
}

func (t *cooldownTracker) evictExpiredLocked(now time.Time) {
	for key, entry := range t.entries {
		if !entry.until.IsZero() && !now.Before(entry.until) {
			delete(t.entries, key)
		}
	}
}

func isRetryableStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func parseRetryAfter(header string, now time.Time) (time.Duration, bool) {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return 0, false
	}

	if seconds, err := strconv.Atoi(trimmed); err == nil {
		if seconds <= 0 {
			return 0, false
		}

		return time.Duration(seconds) * time.Second, true
	}

	if at, err := http.ParseTime(trimmed); err == nil {
		delta := at.Sub(now)
		if delta <= 0 {
			return 0, false
		}

		return delta, true
	}

	return 0, false
}
