package serve

import (
	"errors"
	"net"
	"os"
	"sync"
)

// UnixOption 配置私有 Unix 域套接字监听器的行为。
type UnixOption func(*unixOptions)

type unixOptions struct {
	allowedPeerUIDs map[uint32]struct{}
}

// WithAllowedPeerUIDs 限制允许连接到该 Unix 域套接字的对端进程 UID。
// 启用后，Accept 建连时一次性通过内核对端凭据校验 UID，未授权连接会被立即关闭。
func WithAllowedPeerUIDs(uids ...uint32) UnixOption {
	return func(o *unixOptions) {
		if len(uids) == 0 {
			return
		}

		if o.allowedPeerUIDs == nil {
			o.allowedPeerUIDs = make(map[uint32]struct{}, len(uids))
		}

		for _, uid := range uids {
			o.allowedPeerUIDs[uid] = struct{}{}
		}
	}
}

// UnixListener 持有 Unix 监听器及其独占文件锁，关闭时一起释放。
type UnixListener struct {
	listener        *net.UnixListener
	lock            *os.File
	allowedPeerUIDs map[uint32]struct{}
	once            sync.Once
	closeErr        error
}

// Accept 接收入站连接；配置了对端 UID 白名单时，拒绝并关闭未授权连接后继续监听。
func (l *UnixListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.listener.AcceptUnix()
		if err != nil {
			return nil, err
		}

		if len(l.allowedPeerUIDs) == 0 {
			return conn, nil
		}

		uid, err := peerUID(conn)
		if err != nil {
			_ = conn.Close()
			continue
		}

		if _, ok := l.allowedPeerUIDs[uid]; !ok {
			_ = conn.Close()
			continue
		}

		return conn, nil
	}
}

// Addr 返回监听地址。
func (l *UnixListener) Addr() net.Addr {
	return l.listener.Addr()
}

// Close 先关闭监听器，再关闭锁文件。重复调用返回首次关闭的结果。
func (l *UnixListener) Close() error {
	l.once.Do(func() {
		// 系统在关闭文件描述符时释放 flock。锁文件保留供后续进程竞争同一 inode。
		l.closeErr = errors.Join(l.listener.Close(), l.lock.Close())
	})

	return l.closeErr
}
