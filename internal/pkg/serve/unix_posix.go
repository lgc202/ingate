//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package serve

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ListenUnix 在持有独占文件锁时恢复残留 socket 并监听，直到 UnixListener.Close 释放锁。
// 部署侧须限制目录及其祖先目录的写权限，只允许受信任的进程替换套接字文件。
func ListenUnix(socket string, opts ...UnixOption) (*UnixListener, error) {
	if !filepath.IsAbs(socket) {
		return nil, errors.New("unix socket path must be absolute")
	}

	var cfg unixOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	socket = filepath.Clean(socket)
	if err := checkUnixDirectory(filepath.Dir(socket)); err != nil {
		return nil, err
	}

	lock, err := acquireUnixLock(socket + ".lock")
	if err != nil {
		return nil, err
	}

	if err := recoverUnixSocket(socket); err != nil {
		return nil, errors.Join(err, lock.Close())
	}

	listener, err := listenUnixPath(socket)
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}

	return &UnixListener{
		listener:        listener,
		lock:            lock,
		allowedPeerUIDs: cfg.allowedPeerUIDs,
	}, nil
}

func checkUnixDirectory(directory string) error {
	info, err := os.Lstat(directory)
	if err != nil {
		return fmt.Errorf("inspect Unix socket directory %q: %w", directory, err)
	}

	if !info.IsDir() {
		return fmt.Errorf("unix socket parent %q is not a directory", directory)
	}

	return nil
}

func acquireUnixLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o660)
	if err != nil {
		return nil, fmt.Errorf("open Unix socket instance lock: %w", err)
	}

	if err := lockUnixFile(file); err != nil {
		return nil, errors.Join(fmt.Errorf("acquire Unix socket instance lock: %w", err), file.Close())
	}

	return file, nil
}

func lockUnixFile(file *os.File) error {
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}

	var lockErr error
	if err := conn.Control(func(fd uintptr) {
		lockErr = unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB)
	}); err != nil {
		return err
	}

	return lockErr
}

func recoverUnixSocket(socket string) error {
	// 先检查路径。部分系统的 bind 会沿着悬空符号链接创建 socket。
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("inspect Unix socket: %w", err)
	}

	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("unix socket path is occupied: %w", unix.EADDRINUSE)
	}

	conn, err := net.DialTimeout("unix", socket, 200*time.Millisecond)
	if err == nil {
		return errors.Join(fmt.Errorf("unix socket is active: %w", unix.EADDRINUSE), conn.Close())
	}

	if !errors.Is(err, unix.ECONNREFUSED) {
		return fmt.Errorf("inspect existing Unix listener: %w", err)
	}

	if err := os.Remove(socket); err != nil {
		return fmt.Errorf("remove stale Unix socket: %w", err)
	}

	return nil
}

func listenUnixPath(socket string) (*net.UnixListener, error) {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen on Unix socket: %w", err)
	}

	if err := os.Chmod(socket, 0o660); err != nil {
		return nil, errors.Join(fmt.Errorf("protect Unix socket: %w", err), listener.Close())
	}

	return listener, nil
}
