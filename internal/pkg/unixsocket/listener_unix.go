//go:build unix

// Package unixsocket 监听由部署侧提供的私有 Unix 域套接字。
package unixsocket

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Listen 要求部署先提供运行用户独占的目录，避免 Listen 到 Chmod 之间暴露入口。
// 不修改已有目录权限，不删除残留文件或 socket；占用时由原生 Bind 返回错误。
// 部署侧还须保护祖先目录，避免其他用户替换目录；本检查不是文件系统隔离机制。
func Listen(socket string) (*net.UnixListener, error) {
	if err := checkDirectory(socket); err != nil {
		return nil, err
	}

	return listen(socket)
}

// ListenRecovering 允许独占持有者恢复其私有目录中的残留 socket。
// 调用方须先持有同一服务实例的锁，并持有该锁直至监听结束。
func ListenRecovering(socket string) (*net.UnixListener, error) {
	if err := checkDirectory(socket); err != nil {
		return nil, err
	}

	listener, err := listen(socket)
	if !errors.Is(err, syscall.EADDRINUSE) {
		return listener, err
	}

	info, statErr := os.Lstat(socket)
	if statErr != nil || info.Mode()&os.ModeSocket == 0 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, err
	}

	conn, dialErr := net.DialTimeout("unix", socket, 200*time.Millisecond)
	if dialErr == nil {
		return nil, errors.Join(err, conn.Close())
	}

	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return nil, errors.Join(err, fmt.Errorf("inspect existing Unix listener: %w", dialErr))
	}

	current, statErr := os.Lstat(socket)
	if statErr != nil || !os.SameFile(info, current) {
		return nil, err
	}

	if err := os.Remove(socket); err != nil {
		return nil, fmt.Errorf("remove stale Unix socket: %w", err)
	}

	return listen(socket)
}

func checkDirectory(socket string) error {
	directory := filepath.Dir(socket)
	info, err := os.Stat(directory)
	if err != nil {
		return fmt.Errorf("inspect Unix socket directory %q: %w", directory, err)
	}

	stat := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("socket directory %q must be private and owned by the runtime user", directory)
	}

	return nil
}

func listen(socket string) (*net.UnixListener, error) {
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen on Unix socket: %w", err)
	}

	if err := os.Chmod(socket, 0o600); err != nil {
		return nil, errors.Join(fmt.Errorf("protect Unix socket: %w", err), listener.Close())
	}

	return listener, nil
}
