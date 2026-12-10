// Command ingate-ai-proxy 运行 Ingate AI Proxy。
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/aiproxy"
	"github.com/lgc202/ingate/internal/pkg/version"
)

func main() {
	// 服务模式的信号由 Kratos 持有。
	if err := newCommand().ExecuteContext(context.Background()); err != nil {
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
