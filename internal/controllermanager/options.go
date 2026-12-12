package controllermanager

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const (
	componentName                 = "ingate-controller-manager"
	defaultXDSBindAddress         = ":18000"
	defaultMetricsBindAddress     = ":8080"
	defaultHealthProbeBindAddress = ":8081"
)

// Options 保存 Controller Manager 的启动参数。
type Options struct {
	MasterURL                  string
	Kubeconfig                 string
	ConfigFile                 string
	XDSBindAddress             string
	AIIngressSocket            string
	AIEgressSocket             string
	AccessLogSocket            string
	PolicyRLSSocket            string
	EnvoySystemCABundle        string
	PolicyRLSConnectTimeout    time.Duration
	PolicyRLSFailOpenTimeout   time.Duration
	PolicyRLSFailClosedTimeout time.Duration
	MetricsBindAddress         string
	HealthProbeBindAddress     string
}

// NewOptions 创建采用标准监听地址的启动选项。
func NewOptions() *Options {
	return &Options{
		XDSBindAddress:         defaultXDSBindAddress,
		MetricsBindAddress:     defaultMetricsBindAddress,
		HealthProbeBindAddress: defaultHealthProbeBindAddress,
	}
}

// AddFlags 注册 API 连接、数据面 socket、xDS 和探针相关的启动参数。
func (o *Options) AddFlags(fs *pflag.FlagSet) {
	fs.StringVar(&o.MasterURL, "master", o.MasterURL, "API server address; overrides kubeconfig.")
	fs.StringVar(&o.Kubeconfig, "kubeconfig", o.Kubeconfig, "Path to the API server kubeconfig file.")
	fs.StringVar(&o.ConfigFile, "config", o.ConfigFile, "Path to the controller manager configuration file.")
	fs.StringVar(&o.XDSBindAddress, "xds-bind-address", o.XDSBindAddress, "Address for the xDS ADS server.")
	fs.StringVar(
		&o.AIIngressSocket, "ai-ingress-socket", o.AIIngressSocket,
		"Absolute Envoy-local socket path of the Go AI Proxy; required when model or MCP routes exist.",
	)
	fs.StringVar(
		&o.AIEgressSocket, "ai-egress-socket", o.AIEgressSocket,
		"Absolute Envoy-local socket path for model and MCP egress; required when usable AI targets exist.",
	)
	fs.StringVar(&o.AccessLogSocket, "access-log-socket", o.AccessLogSocket,
		"Absolute Envoy-local ALS socket path; omit to disable public access log reporting.")
	fs.StringVar(&o.PolicyRLSSocket, "policy-rls-socket", o.PolicyRLSSocket,
		"Absolute Envoy-local rate limit service socket path; required by attached HTTPRoutes with rate limiting.")
	fs.StringVar(&o.EnvoySystemCABundle, "envoy-system-ca-bundle", o.EnvoySystemCABundle,
		"Absolute Envoy-local CA bundle path; defaults to /etc/ssl/certs/ca-certificates.crt.")
	fs.DurationVar(&o.PolicyRLSConnectTimeout, "policy-rls-connect-timeout", o.PolicyRLSConnectTimeout,
		"Envoy connection timeout for the rate limit service; defaults to 1s.")
	fs.DurationVar(&o.PolicyRLSFailOpenTimeout, "policy-rls-fail-open-timeout", o.PolicyRLSFailOpenTimeout,
		"Rate limit RPC timeout for fail-open policies; defaults to 50ms.")
	fs.DurationVar(&o.PolicyRLSFailClosedTimeout, "policy-rls-fail-closed-timeout", o.PolicyRLSFailClosedTimeout,
		"Rate limit RPC timeout for fail-closed policies; defaults to 100ms.")
	fs.StringVar(
		&o.MetricsBindAddress, "metrics-bind-address", o.MetricsBindAddress,
		"Address for Prometheus metrics; use 0 to disable.",
	)
	fs.StringVar(
		&o.HealthProbeBindAddress, "health-probe-bind-address", o.HealthProbeBindAddress,
		"Address for health and readiness probes; use 0 to disable.",
	)
}

// Config 根据启动选项创建 Manager 配置。
func (o *Options) Config() (*Config, error) {
	if strings.TrimSpace(o.XDSBindAddress) == "" {
		return nil, errors.New("xDS bind address is required")
	}

	restConfig, err := clientcmd.BuildConfigFromFlags(o.MasterURL, o.Kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("build API server client config: %w", err)
	}

	restConfig = rest.AddUserAgent(restConfig, componentName)

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("register core API types: %w", err)
	}

	if err := gatewayv1alpha1.AddToScheme(scheme); err != nil {
		return nil, fmt.Errorf("register Gateway API types: %w", err)
	}

	return &Config{
		RESTConfig:                 restConfig,
		XDSBindAddress:             o.XDSBindAddress,
		AIIngressSocket:            o.AIIngressSocket,
		AIEgressSocket:             o.AIEgressSocket,
		AccessLogSocket:            o.AccessLogSocket,
		PolicyRLSSocket:            o.PolicyRLSSocket,
		EnvoySystemCABundle:        o.EnvoySystemCABundle,
		PolicyRLSConnectTimeout:    o.PolicyRLSConnectTimeout,
		PolicyRLSFailOpenTimeout:   o.PolicyRLSFailOpenTimeout,
		PolicyRLSFailClosedTimeout: o.PolicyRLSFailClosedTimeout,
		ManagerOptions: ctrl.Options{
			Scheme:                 scheme,
			Metrics:                metricsserver.Options{BindAddress: o.MetricsBindAddress},
			HealthProbeBindAddress: o.HealthProbeBindAddress,
		},
	}, nil
}

// validateSockets 校验所有已配置的 Envoy 本地 UDS 路径均为绝对路径且两两不重复。
// 这些路径位于 Envoy 主机，不在 Controller 主机检查文件存在或创建目录。
func validateSockets(aiIngress, aiEgress, accessLog, policyRLS string) error {
	sockets := []struct {
		name string
		path string
	}{
		{name: "AI ingress", path: aiIngress},
		{name: "AI egress", path: aiEgress},
		{name: "access log", path: accessLog},
		{name: "policy RLS", path: policyRLS},
	}
	seen := make(map[string]string, len(sockets))
	for _, s := range sockets {
		if s.path == "" {
			continue
		}

		if !filepath.IsAbs(s.path) {
			return fmt.Errorf("%s socket must be an absolute path", s.name)
		}

		cleaned := filepath.Clean(s.path)
		if other, exists := seen[cleaned]; exists {
			return fmt.Errorf("%s and %s sockets must differ", other, s.name)
		}

		seen[cleaned] = s.name
	}

	return nil
}

func validateEnvoyOptions(caBundle string, connect, failOpen, failClosed time.Duration) error {
	if caBundle != "" && !filepath.IsAbs(caBundle) {
		return errors.New("system CA bundle must be an absolute path")
	}

	if connect < 0 || failOpen < 0 || failClosed < 0 {
		return errors.New("policy RLS timeouts must be nonnegative")
	}

	return nil
}
