//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package serve

import (
	"errors"
	"net"
)

func peerUID(*net.UnixConn) (uint32, error) {
	return 0, errors.New("unix peer credential verification is unsupported on this platform")
}
