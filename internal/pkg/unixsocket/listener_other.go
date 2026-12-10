//go:build !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd

package unixsocket

import "errors"

// Listen 在不支持私有 Unix socket 实例锁的平台上返回错误。
func Listen(string) (*Listener, error) {
	return nil, errors.New("private socket instance locking is unsupported on this platform")
}
