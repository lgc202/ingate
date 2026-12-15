// Package als 接收本机 Envoy 和 AI Proxy 上报的访问日志，经有界内存缓冲与本地磁盘队列异步投递到 Kafka。
//
// 启动与数据链路：
//
//	Run() [app.go]
//	  ├─ loadConfig()        [config.go]      加载并校验启动 YAML
//	  ├─ kgo.NewClient()                      创建 Kafka 幂等生产者
//	  ├─ unixsocket.Listen()                  监听本机 ALS UDS
//	  ├─ openSpool()         [spool.go]       打开本地磁盘缓冲队列（go-diskqueue）
//	  ├─ newMemoryBuffer()   [buffer.go]      按条数与字节数限流的有界内存缓冲
//	  ├─ newPublisher()      [publisher.go]   后台协程：实时直发 Kafka，异常/饱和落盘并并行回放
//	  └─ newServer()         [server.go]      gRPC 接收 Envoy / Model / MCP 日志，经 convert.go 校验后写入内存缓冲
package als

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/kafka"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
)

const serverShutdownTimeout = 5 * time.Second

// Run 启动 Unix 套接字接收服务，停止接收后将未确认与内存残留记录写入磁盘队列。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	logger, closeLog, err := logconfig.New(config.GetLog())
	if err != nil {
		return fmt.Errorf("initialize ALS log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close ALS log: %w", err))
		}
	}()
	logger = logger.With("service", "ingate-als")

	options, err := kafka.ProducerOptions(config.GetKafka())
	if err != nil {
		return err
	}

	// 允许结束等待尚未确认的投递，由磁盘队列保留原事件供重发。
	options = append(options,
		kgo.MaxBufferedRecords(maxInFlight+accesslog.MaxBatchSize),
		kgo.MaxBufferedBytes((maxInFlight+accesslog.MaxBatchSize)*(maxSpoolKeyBytes+accesslog.MaxEventBytes)),
	)
	client, err := kgo.NewClient(options...)
	if err != nil {
		return fmt.Errorf("create Kafka producer: %w", err)
	}

	defer client.Close()

	listener, err := unixsocket.Listen(config.GetServer().GetSocket())
	if err != nil {
		return err
	}

	defer func() {
		if err := listener.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close ALS listener: %w", err))
		}
	}()

	queue, err := openSpool(config.GetQueuePath(), config.GetQueueBytes(), logger)
	if err != nil {
		return err
	}

	defer func() {
		if err := queue.close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close access log queue: %w", err))
		}
	}()

	buffer := newMemoryBuffer(maxMemoryRecords, maxMemoryBytes)
	sender := newPublisher(client, buffer, queue, logger)
	srv := newServer(buffer, logger)

	publishCtx, cancelPublish := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelPublish()

	publishDone := make(chan error, 1)
	go func() { publishDone <- sender.run(publishCtx) }()

	serveErr := srv.Serve(ctx, listener)

	cancelPublish()
	drainErr := <-publishDone

	return errors.Join(serveErr, drainErr)
}
