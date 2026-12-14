// Command ingate-sink-worker 将 Kafka 访问日志写入 ClickHouse。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/pkg/version"
	"github.com/lgc202/ingate/internal/sinkworker"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ingate-sink-worker: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var config string
	command := &cobra.Command{
		Use:           "ingate-sink-worker",
		Short:         "Write Kafka access logs to ClickHouse",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.Get().Text(),
		RunE: func(command *cobra.Command, _ []string) error {
			return sinkworker.Run(command.Context(), config)
		},
	}
	command.PersistentFlags().StringVar(&config, "conf", "configs/sink-worker.yaml", "sink worker configuration file")
	command.SetVersionTemplate("{{.Version}}\n")
	command.AddCommand(&cobra.Command{
		Use:   "migrate",
		Short: "Apply pending ClickHouse migrations and ensure Kafka topics",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return sinkworker.Migrate(command.Context(), config)
		},
	})

	return command
}
