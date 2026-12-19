package snapshot

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func TestAISnapshotDiskCacheRequiresKEKAndSupportsEncryptedRoundTrip(t *testing.T) {
	t.Parallel()

	cachePath := filepath.Join(t.TempDir(), "ai-snapshot.enc")
	resources := map[string]*aidataplanev1.Resource{
		"authentication/default/openai": {
			Name: "authentication/default/openai",
			Payload: &aidataplanev1.Resource_Authentication{
				Authentication: &aidataplanev1.Authentication{ApiKey: "sk-secret-value"},
			},
		},
	}

	// 未配置 KEK 时严禁将 AI 快照落盘。
	if err := saveEncryptedCache(cachePath, nil, "node-1", gateway.AIResourceType, 7, resources); err == nil {
		t.Fatal("saveEncryptedCache(AIResourceType, nil KEK) succeeded, want error")
	}

	ks, err := crypto.NewKeySet("v1", map[string][]byte{"v1": bytes.Repeat([]byte{0x11}, 32)})
	if err != nil {
		t.Fatalf("NewKeySet() error = %v", err)
	}

	if err := saveEncryptedCache(cachePath, ks, "node-1", gateway.AIResourceType, 7, resources); err != nil {
		t.Fatalf("saveEncryptedCache() error = %v", err)
	}

	// 验证落盘文件为 0600 权限且不包含明文密钥。
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("stat cache file: %v", err)
	}

	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("cache file mode = %o, want 0600", perm)
	}

	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}

	if bytes.Contains(raw, []byte("sk-secret-value")) {
		t.Fatal("encrypted snapshot cache contains plaintext API key")
	}

	loaded, rev, err := loadEncryptedCache(cachePath, ks, "node-1", gateway.AIResourceType)
	if err != nil {
		t.Fatalf("loadEncryptedCache() error = %v", err)
	}

	if rev != 7 || loaded["authentication/default/openai"].GetAuthentication().GetApiKey() != "sk-secret-value" {
		t.Fatalf("loaded cache mismatch: rev=%d", rev)
	}

	// 节点身份（AAD）不匹配时必须解密失败。
	if _, _, err := loadEncryptedCache(cachePath, ks, "node-other", gateway.AIResourceType); err == nil {
		t.Fatal("loadEncryptedCache(mismatched nodeID) succeeded, want AAD failure")
	}
}
