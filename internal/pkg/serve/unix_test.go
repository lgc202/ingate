//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package serve

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestListenUnixRejectsSecondInstanceAndCanReopen(t *testing.T) {
	socket := testUnixSocket(t)
	listener := mustListenUnix(t, socket)

	second, err := ListenUnix(socket)
	if !errors.Is(err, unix.EWOULDBLOCK) {
		if err == nil {
			_ = second.Close()
		}

		t.Fatalf("second ListenUnix() error = %v, want lock contention", err)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Lstat() after Close() = %v, want socket removed", err)
	}

	reopened := mustListenUnix(t, socket)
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

func TestListenUnixRecoversDeadSocket(t *testing.T) {
	socket := testUnixSocket(t)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}

	listener := mustListenUnix(t, socket)
	conn, err := net.Dial("unix", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial recovered socket: %v", err)
	}

	if err := conn.Close(); err != nil {
		t.Error(err)
	}
}

func TestListenUnixLeavesLiveSocketWithoutLock(t *testing.T) {
	socket := testUnixSocket(t)
	active, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	if second, err := ListenUnix(socket); !errors.Is(err, unix.EADDRINUSE) {
		if err == nil {
			_ = second.Close()
		}

		_ = active.Close()
		t.Fatalf("ListenUnix() on live socket = %v, want EADDRINUSE", err)
	}

	if err := active.Close(); err != nil {
		t.Fatal(err)
	}

	// 上一次 Bind 失败不能遗留锁。
	mustListenUnix(t, socket)
}

func TestListenUnixInGroupDirectory(t *testing.T) {
	socket := testUnixSocket(t)
	if err := os.Chmod(filepath.Dir(socket), 0o770); err != nil {
		t.Fatal(err)
	}

	mustListenUnix(t, socket)

	info, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0o660 {
		t.Errorf("socket permissions = %o, want 0660", info.Mode().Perm())
	}
}

func TestListenUnixLeavesSocketSymlinkInPlace(t *testing.T) {
	socket := testUnixSocket(t)
	target := socket + ".target"
	if err := os.Symlink(target, socket); err != nil {
		t.Fatal(err)
	}

	if listener, err := ListenUnix(socket); !errors.Is(err, unix.EADDRINUSE) {
		if err == nil {
			_ = listener.Close()
		}

		t.Fatalf("ListenUnix() on a symlink = %v, want EADDRINUSE", err)
	}

	got, err := os.Readlink(socket)
	if err != nil || got != target {
		t.Errorf("symlink after ListenUnix() = %q, %v, want %q and nil", got, err, target)
	}
}

func TestListenUnixLeavesRegularFileInPlace(t *testing.T) {
	socket := testUnixSocket(t)
	if err := os.WriteFile(socket, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if listener, err := ListenUnix(socket); err == nil {
		_ = listener.Close()
		t.Fatal("ListenUnix() replaced a regular file")
	}

	data, err := os.ReadFile(socket)
	if err != nil || string(data) != "keep" {
		t.Fatalf("regular file after ListenUnix() = %q, %v, want keep and nil", data, err)
	}
}

func TestListenUnixAllowedPeerUIDs(t *testing.T) {
	currentUID := uint32(os.Geteuid())

	t.Run("accepts matching peer UID", func(t *testing.T) {
		socket := testUnixSocket(t)
		listener := mustListenUnix(t, socket, WithAllowedPeerUIDs(currentUID))

		accepted := make(chan net.Conn, 1)
		errCh := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				errCh <- err
				return
			}

			accepted <- conn
		}()

		client, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatalf("dial unix socket: %v", err)
		}

		defer func() { _ = client.Close() }()

		select {
		case srvConn := <-accepted:
			_ = srvConn.Close()
		case err := <-errCh:
			t.Fatalf("Accept() error = %v, want nil", err)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for Accept()")
		}
	})

	t.Run("rejects mismatched peer UID without stopping listener", func(t *testing.T) {
		socket := testUnixSocket(t)
		deniedUID := currentUID + 1
		listener := mustListenUnix(t, socket, WithAllowedPeerUIDs(deniedUID))

		acceptDone := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				_ = conn.Close()
				acceptDone <- errors.New("unexpectedly accepted unauthorized peer")

				return
			}

			acceptDone <- err
		}()

		client, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatalf("dial unix socket: %v", err)
		}

		defer func() { _ = client.Close() }()

		_ = client.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 1)
		_, readErr := client.Read(buf)
		if !errors.Is(readErr, io.EOF) {
			t.Fatalf("unauthorized peer Read() error = %v, want EOF from immediate close", readErr)
		}

		if err := listener.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}

		select {
		case err := <-acceptDone:
			if !errors.Is(err, net.ErrClosed) {
				t.Errorf("Accept() after Close() error = %v, want net.ErrClosed", err)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for Accept() exit after Close()")
		}
	})
}

func testUnixSocket(t *testing.T) string {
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

func mustListenUnix(t *testing.T, socket string, opts ...UnixOption) *UnixListener {
	t.Helper()

	listener, err := ListenUnix(socket, opts...)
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
