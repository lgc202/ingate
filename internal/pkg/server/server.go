// Package server 提供跨组件复用的传输层服务生命周期抽象与 HTTP/gRPC 运行外壳。
//
// 本包只承载协议无关的监听、启动、并发编排与有界优雅停机；
// 具体的路由挂载、中间件与业务服务注册由各组件自己的 server 包完成。
package server

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	defaultReadHeaderTimeout = 10 * time.Second
	// defaultShutdownTimeout 限制停机排空等待，避免退出被长请求无限拖住。
	defaultShutdownTimeout = 10 * time.Second
)

// Server 定义传输层服务的统一生命周期接口。
type Server interface {
	Run(ctx context.Context) error
}

// Run 并发运行一个或多个服务；忽略 nil 项。
// 任一服务提前退出或外层 ctx 取消时，立即通知其余服务执行有界优雅停机并汇总错误。
func Run(ctx context.Context, servers ...Server) error {
	active := make([]Server, 0, len(servers))
	for _, srv := range servers {
		if srv != nil {
			active = append(active, srv)
		}
	}

	switch len(active) {
	case 0:
		return nil
	case 1:
		return active[0].Run(ctx)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errs := make([]error, len(active))
	var wg sync.WaitGroup
	for i, srv := range active {
		wg.Go(func() {
			defer cancel()
			errs[i] = srv.Run(runCtx)
		})
	}

	wg.Wait()

	return errors.Join(errs...)
}
