package crypto

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKeySetReloaderRotatesAndRetainsLKGOnInvalidFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "kek.json")
	k1 := bytes.Repeat([]byte{0x11}, 32)
	k2 := bytes.Repeat([]byte{0x22}, 32)

	writeKeys := func(active string, keys map[string][]byte) {
		t.Helper()
		encoded := make(map[string]string, len(keys))
		for id, raw := range keys {
			encoded[id] = base64.StdEncoding.EncodeToString(raw)
		}

		raw, err := json.Marshal(keyFileDocument{ActiveKeyID: active, KeysBase64: encoded})
		if err != nil {
			t.Fatalf("marshal KEK file: %v", err)
		}

		if err := os.WriteFile(keyPath, raw, 0o600); err != nil {
			t.Fatalf("write KEK file: %v", err)
		}
	}

	writeKeys("v1", map[string][]byte{"v1": k1})

	reloader, err := NewKeySetReloader(keyPath, 20*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewKeySetReloader() error = %v", err)
	}

	aad := []byte("secret:default/prod/openai")
	ctV1, err := reloader.Current().Encrypt([]byte("api-key-1"), aad)
	if err != nil {
		t.Fatalf("Encrypt(v1) error = %v", err)
	}

	// 滚动升级至 v2（同时保留 v1 解密旧密文）。
	writeKeys("v2", map[string][]byte{"v1": k1, "v2": k2})
	reloader.reloadOnce(context.Background())

	if got := reloader.Current().ActiveKeyID(); got != "v2" {
		t.Fatalf("ActiveKeyID() after rotation = %q, want v2", got)
	}

	if plain, err := reloader.Current().Decrypt(ctV1, aad); err != nil || string(plain) != "api-key-1" {
		t.Fatalf("Decrypt(v1 ciphertext with v2 keyset) = (%q, %v), want api-key-1", plain, err)
	}

	// 写入损坏文件必须保留 LKG KeySet（v2）。
	if err := os.WriteFile(keyPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	reloader.reloadOnce(context.Background())
	if got := reloader.Current().ActiveKeyID(); got != "v2" {
		t.Fatalf("ActiveKeyID() after corrupt reload = %q, want LKG v2", got)
	}
}
