package crypto

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
)

const defaultReloadInterval = 30 * time.Second

type keyFileDocument struct {
	ActiveKeyID string            `json:"activeKeyID"`
	KeysBase64  map[string]string `json:"keysBase64"`
}

// KeySetReloader 监听 KMS/Vault 挂载的密钥文件并实现无感滚动轮换（serve.Runner）。
// 文件损坏或解析失败时自动保留上一份有效 KeySet，确保加解密不中断。
type KeySetReloader struct {
	path     string
	interval time.Duration
	logger   *slog.Logger

	current  atomic.Pointer[KeySet]
	lastHash [sha256.Size]byte
}

// NewKeySetReloader 立即加载并校验初始密钥文件，构造热轮换管理器。
func NewKeySetReloader(path string, interval time.Duration, logger *slog.Logger) (*KeySetReloader, error) {
	if interval <= 0 {
		interval = defaultReloadInterval
	}

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	ks, hash, err := loadKeySetFile(path)
	if err != nil {
		return nil, err
	}

	r := &KeySetReloader{
		path:     path,
		interval: interval,
		logger:   logger,
		lastHash: hash,
	}
	r.current.Store(ks)

	return r, nil
}

// Current 无锁返回当前生效的 KeySet。
func (r *KeySetReloader) Current() *KeySet {
	return r.current.Load()
}

// Run 周期检查密钥文件摘要变化并热替换 KeySet，实现 serve.Runner。
func (r *KeySetReloader) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			r.reloadOnce(ctx)
		}
	}
}

func (r *KeySetReloader) reloadOnce(ctx context.Context) {
	ks, hash, err := loadKeySetFile(r.path)
	if err != nil {
		r.logger.WarnContext(ctx, "reload KEK file failed; retaining active KeySet", "path", r.path, "error", err)
		return
	}

	if hash == r.lastHash {
		return
	}

	r.current.Store(ks)
	r.lastHash = hash
	r.logger.InfoContext(ctx, "rotated active KEK KeySet from file", "path", r.path, "active_key_id", ks.ActiveKeyID())
}

func loadKeySetFile(path string) (*KeySet, [sha256.Size]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, [sha256.Size]byte{}, fmt.Errorf("read KEK file %q: %w", path, err)
	}

	var doc keyFileDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, [sha256.Size]byte{}, fmt.Errorf("decode KEK file %q: %w", path, err)
	}

	keys := make(map[string][]byte, len(doc.KeysBase64))
	for id, encoded := range doc.KeysBase64 {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, [sha256.Size]byte{}, fmt.Errorf("decode KEK %q: %w", id, err)
		}

		keys[id] = decoded
	}

	ks, err := NewKeySet(doc.ActiveKeyID, keys)
	if err != nil {
		return nil, [sha256.Size]byte{}, err
	}

	return ks, sha256.Sum256(raw), nil
}
