// Package unixsocket 监听由部署侧提供的私有 Unix 域套接字。
package unixsocket

import (
	"errors"
	"net"
	"os"
	"sync"
)

// Listener 持有 Unix 监听器及其独占锁，关闭时一起释放。
type Listener struct {
	listener *net.UnixListener
	lock     *os.File
	once     sync.Once
	closeErr error
}

// Accept 接收入站连接。
func (l *Listener) Accept() (net.Conn, error) {
	return l.listener.Accept()
}

// Addr 返回监听地址。
func (l *Listener) Addr() net.Addr {
	return l.listener.Addr()
}

// Close 先关闭监听器，再关闭锁文件。重复调用返回首次关闭的结果。
func (l *Listener) Close() error {
	l.once.Do(func() {
		// 系统在关闭文件描述符时释放 flock。锁文件保留供后续进程竞争同一 inode。
		l.closeErr = errors.Join(l.listener.Close(), l.lock.Close())
	})

	return l.closeErr
}
