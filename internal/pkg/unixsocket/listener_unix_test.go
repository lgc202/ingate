//go:build unix

package unixsocket

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListenRecoveringOnlyReplacesStaleSocket(t *testing.T) {
	// macOS 的默认测试目录可能超出 Unix socket 路径上限。
	dir, err := os.MkdirTemp("/tmp", "ingate-uds-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(dir, "service.sock")
	listener, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	if second, err := ListenRecovering(path); err == nil {
		_ = second.Close()
		t.Fatal("ListenRecovering(active socket) succeeded, want rejection")
	}

	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	recovered, err := ListenRecovering(path)
	if err != nil {
		t.Fatalf("ListenRecovering(stale socket) error = %v, want nil", err)
	}

	if err := recovered.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if second, err := ListenRecovering(path); err == nil {
		_ = second.Close()
		t.Fatal("ListenRecovering(regular file) succeeded, want rejection")
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "keep" {
		t.Fatalf("regular file after recovery attempt = %q, %v, want keep and nil", data, err)
	}
}
