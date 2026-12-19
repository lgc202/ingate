// ingate-control-plane 提供统一网关控制面进程，通过显式子命令（all / api / xds / analyzer / migrate）运行。
package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/controlplane"
	"github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/version"
)

type runFlags struct {
	configPath      string
	declarativeFile string
	autoMigrate     bool
}

func main() {
	if err := newRootCommand().Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "ingate-control-plane: %v\n", err)
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	flags := &runFlags{}

	root := &cobra.Command{
		Use:           "ingate-control-plane",
		Short:         "Ingate unified control plane (Admin API, Console, Delta ADS xDS, Analyzer)",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.Get().String(),
	}

	root.PersistentFlags().StringVar(&flags.configPath, "config", "", "path to control plane YAML config file")

	root.AddCommand(
		newRoleCommand("all", "Run Admin API, Console, and xDS control plane in one process", controlplane.RoleAll, flags),
		newRoleCommand("api", "Run Admin API and optional static Console only", controlplane.RoleAPI, flags),
		newRoleCommand("xds", "Run reconciler, Delta ADS xDS, and heartbeat service only", controlplane.RoleXDS, flags),
		newRoleCommand("analyzer", "Run bounded-memory API/account security analyzer worker only", controlplane.RoleAnalyzer, flags),
		newMigrateCommand(flags),
	)

	return root
}

func newRoleCommand(use, short string, roles controlplane.RoleMask, flags *runFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := controlplane.LoadConfig(flags.configPath)
			if err != nil {
				return err
			}

			logger := newLogger(cfg.Log)
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			return controlplane.Run(ctx, cfg, controlplane.RunOptions{
				Roles:           roles,
				DeclarativeFile: flags.declarativeFile,
				AutoMigrate:     flags.autoMigrate,
				Logger:          logger,
			})
		},
	}

	cmd.Flags().StringVar(&flags.declarativeFile, "config-file", "", "path to DB-less declarative YAML snapshot (read-only mode)")
	cmd.Flags().BoolVar(&flags.autoMigrate, "auto-migrate", true, "run PostgreSQL migrations automatically on startup")

	return cmd
}

func newMigrateCommand(flags *runFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Run PostgreSQL schema migrations for configstore and opsstore",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := controlplane.LoadConfig(flags.configPath)
			if err != nil {
				return err
			}

			return controlplane.Migrate(cmd.Context(), cfg)
		},
	}
}

func newLogger(cfg controlplane.LogConfig) *slog.Logger {
	logger, _, err := log.New(log.Config{
		Level:  cfg.Level,
		Format: cfg.Format,
	})
	if err != nil {
		return slog.Default()
	}

	return logger
}
