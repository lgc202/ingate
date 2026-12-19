// Package serve 提供跨组件复用的服务生命周期编排、HTTP/gRPC 运行外壳与私有 Unix 域套接字监听。
//
// 本包只承载协议无关的监听、权限校验、并发编排与有界优雅停机；
// 具体的路由挂载、中间件与业务服务注册由各组件自己的 server 包完成。
package serve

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

// Runner 定义主动循环或传输层服务的统一生命周期接口。
type Runner interface {
	Run(ctx context.Context) error
}

// RunnerFunc 将函数适配为 Runner。
type RunnerFunc func(ctx context.Context) error

// Run 调用底层运行函数。
func (f RunnerFunc) Run(ctx context.Context) error {
	return f(ctx)
}

// Run 并发运行一个或多个 Runner；忽略 nil 项。
// 任一 Runner 提前退出或外层 ctx 取消时，立即通知其余 Runner 执行有界优雅停机并汇总错误。
func Run(ctx context.Context, runners ...Runner) error {
	active := make([]Runner, 0, len(runners))
	for _, runner := range runners {
		if runner != nil {
			active = append(active, runner)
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
	for i, runner := range active {
		wg.Go(func() {
			defer cancel()
			errs[i] = runner.Run(runCtx)
		})
	}

	wg.Wait()

	return errors.Join(errs...)
}
