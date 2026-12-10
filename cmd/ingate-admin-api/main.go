// Command ingate-admin-api 运行 Ingate Admin API。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/adminapi"
	"github.com/lgc202/ingate/internal/pkg/version"
)

func main() {
	// 服务模式的信号由 Kratos 持有。
	if err := newCommand().ExecuteContext(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "ingate-admin-api: %v\n", err)
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var config string
	cmd := &cobra.Command{
		Use:           "ingate-admin-api",
		Short:         "Run the Ingate Admin API",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.Get().Text(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return adminapi.Run(cmd.Context(), config)
		},
	}
	cmd.PersistentFlags().StringVar(&config, "conf", "configs/admin-api.yaml", "Admin API configuration file")
	cmd.SetVersionTemplate("{{.Version}}\n")
	cmd.AddCommand(&cobra.Command{
		Use:   "migrate",
		Short: "Apply pending database migrations and exit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runMigration(cmd.Context(), config)
		},
	})

	return cmd
}

func runMigration(ctx context.Context, config string) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	return adminapi.Migrate(ctx, config)
}
