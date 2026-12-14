// Command ingate-ai-proxy 运行 Ingate AI Proxy。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/aiproxy"
	"github.com/lgc202/ingate/internal/pkg/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ingate-ai-proxy: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var config string
	cmd := &cobra.Command{
		Use:           "ingate-ai-proxy",
		Short:         "Run the Ingate AI Proxy",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.Get().Text(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return aiproxy.Run(cmd.Context(), config)
		},
	}
	cmd.Flags().StringVar(&config, "conf", "configs/ai-proxy.yaml", "AI Proxy configuration file")
	cmd.SetVersionTemplate("{{.Version}}\n")

	return cmd
}
