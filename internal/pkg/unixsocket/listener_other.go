//go:build !unix

package unixsocket

import (
	"errors"
	"net"
)

// Listen 在不支持私有 Unix socket 的平台上返回错误。
func Listen(string) (*net.UnixListener, error) {
	return nil, errors.New("private sockets require a Unix platform")
}

// ListenRecovering 对不支持 Unix socket 的平台返回与 Listen 相同的错误。
func ListenRecovering(socket string) (*net.UnixListener, error) {
	return Listen(socket)
}
