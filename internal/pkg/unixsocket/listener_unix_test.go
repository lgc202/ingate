//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package unixsocket

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestListenRejectsSecondInstanceAndCanReopen(t *testing.T) {
	socket := testSocket(t)
	listener := mustListen(t, socket)

	second, err := Listen(socket)
	if !errors.Is(err, unix.EWOULDBLOCK) {
		if err == nil {
			_ = second.Close()
		}

		t.Fatalf("second Listen() error = %v, want lock contention", err)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Lstat() after Close() = %v, want socket removed", err)
	}

	reopened := mustListen(t, socket)
	if err := listener.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}

	conn, err := net.Dial("unix", reopened.Addr().String())
	if err != nil {
		t.Fatalf("dial reopened socket: %v", err)
	}

	if err := conn.Close(); err != nil {
		t.Error(err)
	}
}

func TestListenRecoversDeadSocket(t *testing.T) {
	socket := testSocket(t)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}

	listener := mustListen(t, socket)
	conn, err := net.Dial("unix", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial recovered socket: %v", err)
	}

	if err := conn.Close(); err != nil {
		t.Error(err)
	}
}

func TestListenLeavesLiveSocketWithoutLock(t *testing.T) {
	socket := testSocket(t)
	active, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	if second, err := Listen(socket); !errors.Is(err, unix.EADDRINUSE) {
		if err == nil {
			_ = second.Close()
		}

		_ = active.Close()
		t.Fatalf("Listen() on live socket = %v, want EADDRINUSE", err)
	}

	if err := active.Close(); err != nil {
		t.Fatal(err)
	}

	// 上一次 Bind 失败不能遗留锁。
	mustListen(t, socket)
}

func TestListenInGroupDirectory(t *testing.T) {
	socket := testSocket(t)
	if err := os.Chmod(filepath.Dir(socket), 0o770); err != nil {
		t.Fatal(err)
	}

	mustListen(t, socket)

	info, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0o660 {
		t.Errorf("socket permissions = %o, want 0660", info.Mode().Perm())
	}
}

func TestListenLeavesSocketSymlinkInPlace(t *testing.T) {
	socket := testSocket(t)
	target := socket + ".target"
	if err := os.Symlink(target, socket); err != nil {
		t.Fatal(err)
	}

	if listener, err := Listen(socket); !errors.Is(err, unix.EADDRINUSE) {
		if err == nil {
			_ = listener.Close()
		}

		t.Fatalf("Listen() on a symlink = %v, want EADDRINUSE", err)
	}

	got, err := os.Readlink(socket)
	if err != nil || got != target {
		t.Errorf("symlink after Listen() = %q, %v, want %q and nil", got, err, target)
	}
}

func TestListenLeavesRegularFileInPlace(t *testing.T) {
	socket := testSocket(t)
	if err := os.WriteFile(socket, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if listener, err := Listen(socket); err == nil {
		_ = listener.Close()
		t.Fatal("Listen() replaced a regular file")
	}

	data, err := os.ReadFile(socket)
	if err != nil || string(data) != "keep" {
		t.Fatalf("regular file after Listen() = %q, %v, want keep and nil", data, err)
	}
}

func testSocket(t *testing.T) string {
	t.Helper()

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

	return filepath.Join(dir, "service.sock")
}

func mustListen(t *testing.T, socket string) *Listener {
	t.Helper()

	listener, err := Listen(socket)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})

	return listener
}
