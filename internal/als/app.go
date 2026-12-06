// Package als 接收本地访问日志并异步投递到 Kafka。
package als

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"

	"github.com/lgc202/ingate/internal/pkg/accesslog/kafka"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
)

// Run 启动 Unix 套接字接收服务，停止接收后将剩余批次交给磁盘队列。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	options, err := kafka.Options(config.GetKafka())
	if err != nil {
		return err
	}

	queue, err := openSpool(config.GetQueuePath(), config.GetQueueBytes())
	if err != nil {
		return err
	}

	defer func() {
		if err := queue.db.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close access log queue: %w", err))
		}
	}()

	// 允许结束等待尚未确认的投递，由磁盘队列保留原事件供重发。
	options = append(options, kgo.AllowIdempotentProduceCancellation())
	client, err := kgo.NewClient(options...)
	if err != nil {
		return fmt.Errorf("create Kafka producer: %w", err)
	}

	defer client.Close()

	listener, err := unixsocket.ListenRecovering(config.GetSocket())
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "ingate-als")
	sender := &publisher{produce: client.TryProduce, spool: queue, logger: logger, queue: make(chan []*kgo.Record, memoryBatches)}
	server := newServer(sender.enqueue, logger)

	publishCtx, cancelPublish := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelPublish()

	publishDone := make(chan error, 1)
	go func() { publishDone <- sender.run(publishCtx) }()

	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	select {
	case <-ctx.Done():
		server.Stop()
		err = <-serveDone
	case err = <-serveDone:
		server.Stop()
	}

	cancelPublish()
	drainErr := <-publishDone
	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return errors.Join(fmt.Errorf("serve access logs: %w", err), drainErr)
	}

	return drainErr
}
