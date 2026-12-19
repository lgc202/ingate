//go:build !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd

package serve

import "errors"

// ListenUnix 在不支持私有 Unix socket 实例锁的平台上返回错误。
func ListenUnix(string, ...UnixOption) (*UnixListener, error) {
	return nil, errors.New("private socket instance locking is unsupported on this platform")
}
