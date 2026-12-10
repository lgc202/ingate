// Command ingate-policy 运行 Ingate 数据面策略服务。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/pkg/version"
	"github.com/lgc202/ingate/internal/policy"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ingate-policy: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var config string
	command := &cobra.Command{
		Use:           "ingate-policy",
		Short:         "Run the Ingate dataplane policy service",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.Get().Text(),
		RunE: func(command *cobra.Command, _ []string) error {
			return policy.Run(command.Context(), config)
		},
	}
	command.Flags().StringVar(&config, "conf", "configs/policy.yaml", "Policy configuration file")
	command.SetVersionTemplate("{{.Version}}\n")

	return command
}
