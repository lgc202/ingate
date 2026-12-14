package controllermanager

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	ctrl "sigs.k8s.io/controller-runtime"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/lgc202/ingate/internal/controllermanager/conf"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/xds"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func loadConfig(path string) (*conf.Bootstrap, error) {
	config := new(conf.Bootstrap)
	if err := pkgconf.LoadYAMLProto(path, config); err != nil {
		return nil, err
	}

	return config, nil
}

func buildConfig(bootstrap *conf.Bootstrap) (*Config, error) {
	server := bootstrap.GetServer()
	xdsAddr, err := resolveBindAddress("xDS", server.GetXdsBindAddress(), defaultXDSBindAddress)
	if err != nil {
		return nil, err
	}

	metricsAddr, err := resolveBindAddress("metrics", server.GetMetricsBindAddress(), defaultMetricsBindAddress)
	if err != nil {
		return nil, err
	}

	healthAddr, err := resolveBindAddress("health probe", server.GetHealthProbeBindAddress(), defaultHealthProbeBindAddress)
	if err != nil {
		return nil, err
	}

	dp := bootstrap.GetDataplane()
	if err := validateSockets(
		dp.GetAiIngressSocket(), dp.GetAiEgressSocket(), dp.GetAccessLogSocket(), dp.GetPolicySocket(),
	); err != nil {
		return nil, err
	}

	connectTimeout := dp.GetPolicyRlsConnectTimeout().AsDuration()
	failOpenTimeout := dp.GetPolicyRlsFailOpenTimeout().AsDuration()
	failClosedTimeout := dp.GetPolicyRlsFailClosedTimeout().AsDuration()
	if err := validateEnvoyOptions(dp.GetEnvoySystemCaBundle(), connectTimeout, failOpenTimeout, failClosedTimeout); err != nil {
		return nil, err
	}

	security, err := discoverySecurity(bootstrap.GetDiscoverySecurity())
	if err != nil {
		return nil, err
	}

	api := bootstrap.GetApiServer()
	restConfig, err := clientcmd.BuildConfigFromFlags(api.GetMaster(), api.GetKubeconfig())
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
		XDSBindAddress:             xdsAddr,
		XDSSecurity:                security,
		AIIngressSocket:            dp.GetAiIngressSocket(),
		AIEgressSocket:             dp.GetAiEgressSocket(),
		AccessLogSocket:            dp.GetAccessLogSocket(),
		PolicySocket:               dp.GetPolicySocket(),
		EnvoySystemCABundle:        dp.GetEnvoySystemCaBundle(),
		PolicyRLSConnectTimeout:    connectTimeout,
		PolicyRLSFailOpenTimeout:   failOpenTimeout,
		PolicyRLSFailClosedTimeout: failClosedTimeout,
		ManagerOptions: ctrl.Options{
			Scheme:                 scheme,
			Metrics:                metricsserver.Options{BindAddress: metricsAddr},
			HealthProbeBindAddress: healthAddr,
		},
	}, nil
}

func resolveBindAddress(name, configured, fallback string) (string, error) {
	if configured == "" {
		return fallback, nil
	}

	if strings.TrimSpace(configured) == "" {
		return "", fmt.Errorf("%s bind address must not be blank", name)
	}

	return configured, nil
}

func discoverySecurity(config *conf.DiscoverySecurity) (*xds.Security, error) {
	if config == nil {
		return nil, nil
	}

	return xds.LoadSecurity(xds.SecurityConfig{
		CertificateFile: config.GetCertificateFile(),
		PrivateKeyFile:  config.GetPrivateKeyFile(),
		ClientCAFile:    config.GetClientCaFile(),
		Clients:         config.GetClients(),
	})
}

// validateSockets 校验所有已配置的 Envoy 本地 UDS 路径均为绝对路径且两两不重复。
// 这些路径位于 Envoy 主机，不在 Controller 主机检查文件存在或创建目录。
func validateSockets(aiIngress, aiEgress, accessLog, policy string) error {
	sockets := []struct {
		name string
		path string
	}{
		{name: "AI ingress", path: aiIngress},
		{name: "AI egress", path: aiEgress},
		{name: "access log", path: accessLog},
		{name: "policy", path: policy},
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
