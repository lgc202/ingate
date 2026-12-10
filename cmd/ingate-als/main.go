// Command ingate-als 运行 Ingate 访问日志接收服务。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/als"
	"github.com/lgc202/ingate/internal/pkg/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ingate-als: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var config string
	command := &cobra.Command{
		Use:           "ingate-als",
		Short:         "Run the Ingate access log receiver",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.Get().Text(),
		RunE: func(command *cobra.Command, _ []string) error {
			return als.Run(command.Context(), config)
		},
	}
	command.Flags().StringVar(&config, "conf", "configs/als.yaml", "ALS configuration file")
	command.SetVersionTemplate("{{.Version}}\n")

	return command
}
