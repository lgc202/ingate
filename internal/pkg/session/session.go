// Package session 定义登录态不透明会话 Token 到业务账号主体的映射存储契约。
// 与可 limit/N 降级的 ratelimit 不同，身份映射要求精确语义：Redis 抖动时仅走本地短 TTL 只读热缓存，
// 未命中显式返回 ErrDegraded，由上层按路由策略选择 FailOpen（打 session_degraded 标）或 503 FailClosed。
// 具体实现位于子包：memory、redis。
package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

var (
	// ErrNotFound 表示会话 Token 不存在或已过期。
	ErrNotFound = errors.New("login session not found")
	// ErrDegraded 表示后端会话存储不可用且本地只读热缓存未命中，调用方须显式执行 FailOpen 或 FailClosed。
	ErrDegraded = errors.New("login session store degraded")
)

// Principal 描述单个已识别的业务账号身份。
type Principal struct {
	Namespace string            `json:"namespace"`
	AccountID string            `json:"accountId"`
	Username  string            `json:"username,omitempty"`
	Source    string            `json:"source,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// Store 定义不透明会话映射的读写接缝（生命周期由组合根管理，不暴露 Close）。
type Store interface {
	Put(ctx context.Context, namespace, tokenHash string, principal Principal, ttl time.Duration) error
	Get(ctx context.Context, namespace, tokenHash string) (Principal, error)
	Delete(ctx context.Context, namespace, tokenHash string) error
}

// HashToken 对原始不透明会话 Token 执行 SHA-256 摘要，避免明文凭据进入存储键或日志。
func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}
