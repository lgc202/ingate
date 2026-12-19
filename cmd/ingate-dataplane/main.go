// ingate-dataplane 提供统一数据面协同进程，通过显式子命令（all / edge / ai）运行。
// 不提供隐式默认角色以防生产误配；即使在 all 单机模式下，edge 与 ai 仍严格通过本机 UDS gRPC 通信。
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/dataplane/ai"
	"github.com/lgc202/ingate/internal/dataplane/edge"
	"github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/serve"
	"github.com/lgc202/ingate/internal/pkg/version"
)

func main() {
	if err := newRootCommand().Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "ingate-dataplane: %v\n", err)
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "ingate-dataplane",
		Short:         "Ingate unified data plane companion (explicit subcommands: all, edge, ai)",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version.Get().String(),
	}

	root.AddCommand(
		newEdgeCommand(),
		newAICommand(),
		newAllCommand(),
	)

	return root
}

func newEdgeCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "edge",
		Short: "Run edge companion (ext_proc, two-phase rate limiting, ALS WAL, discovery)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := edge.LoadConfig(configPath)
			if err != nil {
				return err
			}

			logger := newLogger(cfg.Log.Level, cfg.Log.Format)
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			return edge.Run(ctx, cfg, logger)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "path to edge YAML config file")

	return cmd
}

func newAICommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "ai",
		Short: "Run AI/MCP proxy (OpenAI/Anthropic SSE translation & MCP aggregation)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := ai.LoadConfig(configPath)
			if err != nil {
				return err
			}

			logger := newLogger(cfg.Log.Level, cfg.Log.Format)
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			return ai.Run(ctx, cfg, logger)
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "path to AI YAML config file")

	return cmd
}

func newAllCommand() *cobra.Command {
	var (
		edgeConfigPath string
		aiConfigPath   string
	)

	cmd := &cobra.Command{
		Use:   "all",
		Short: "Run edge and ai in one process for standalone/compact mode (still bridged via UDS gRPC)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			edgeCfg, err := edge.LoadConfig(edgeConfigPath)
			if err != nil {
				return err
			}

			aiCfg, err := ai.LoadConfig(aiConfigPath)
			if err != nil {
				return err
			}

			logger := newLogger(edgeCfg.Log.Level, edgeCfg.Log.Format)
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			return serve.Run(ctx,
				serve.RunnerFunc(func(runCtx context.Context) error {
					return edge.Run(runCtx, edgeCfg, logger)
				}),
				serve.RunnerFunc(func(runCtx context.Context) error {
					return ai.Run(runCtx, aiCfg, logger)
				}),
			)
		},
	}

	cmd.Flags().StringVar(&edgeConfigPath, "edge-config", "", "path to edge YAML config file")
	cmd.Flags().StringVar(&aiConfigPath, "ai-config", "", "path to AI YAML config file")

	return cmd
}

func newLogger(level, format string) *slog.Logger {
	logger, _, err := log.New(log.Config{
		Level:  level,
		Format: format,
	})
	if err != nil {
		return slog.Default()
	}

	return logger
}
