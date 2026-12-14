package controllermanager

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const (
	componentName                 = "ingate-controller-manager"
	defaultConfigFile             = "configs/controller-manager.yaml"
	defaultXDSBindAddress         = ":18000"
	defaultMetricsBindAddress     = ":8080"
	defaultHealthProbeBindAddress = ":8081"
)

// NewCommand 创建 Controller Manager 的根命令。
func NewCommand(ctx context.Context) *cobra.Command {
	configFile := defaultConfigFile
	cmd := &cobra.Command{
		Use:     componentName,
		Short:   "Run the Ingate controller manager",
		Version: version.Get().Text(),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return Run(cmd.Context(), configFile)
		},
	}
	cmd.SetContext(ctx)
	cmd.SetVersionTemplate("{{.Version}}\n")
	cmd.Flags().StringVar(&configFile, "conf", configFile, "Path to the controller manager configuration file.")

	return cmd
}

// Run 加载配置并启动 Manager，直到 ctx 取消或运行失败。
func Run(ctx context.Context, configFile string) error {
	bootstrap, err := loadConfig(configFile)
	if err != nil {
		return err
	}

	// 先完成配置校验、kubeconfig 与 Scheme 组装，再取得需要关闭的数据库连接池。
	config, err := buildConfig(bootstrap)
	if err != nil {
		return err
	}

	pool, err := postgres.Open(ctx, bootstrap.GetPostgres())
	if err != nil {
		return fmt.Errorf("open PostgreSQL projection store: %w", err)
	}

	defer pool.Close()

	// 保留数据库不可用时拒绝启动的产品策略，不把探测放回共享客户端。
	pingCtx, cancelPing := context.WithTimeout(ctx, bootstrap.GetPostgres().GetPingTimeout().AsDuration())
	defer cancelPing()
	if err := pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("verify PostgreSQL projection connection: %w", err)
	}

	manager, err := config.New(pool)
	if err != nil {
		return err
	}

	if err := manager.Start(ctx); err != nil {
		return fmt.Errorf("run controller manager: %w", err)
	}

	return nil
}
