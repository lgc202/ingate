package controllermanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/durationpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/lgc202/ingate/internal/controllermanager/conf"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestExampleConfig(t *testing.T) {
	config, err := loadConfig("../../configs/controller-manager.yaml")
	if err != nil {
		t.Fatalf("loadConfig(example) error = %v, want nil", err)
	}

	if config.GetPostgres().GetDsn() == "" {
		t.Error("loadConfig(example) PostgreSQL DSN is empty")
	}

	want := &pkgconf.Postgres{
		Dsn:                   config.GetPostgres().GetDsn(),
		MaxConnections:        20,
		MinConnections:        2,
		ConnectionMaxLifetime: durationpb.New(30 * time.Minute),
		ConnectionMaxIdleTime: durationpb.New(5 * time.Minute),
		PingTimeout:           durationpb.New(3 * time.Second),
	}
	if diff := cmp.Diff(want, config.GetPostgres(), protocmp.Transform()); diff != "" {
		t.Errorf("example PostgreSQL config mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadConfigRejectsInvalidPoolAndProbeSettings(t *testing.T) {
	data, err := os.ReadFile("../../configs/controller-manager.yaml")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		old  string
		new  string
	}{
		{name: "min exceeds max", old: "min_connections: 2", new: "min_connections: 21"},
		{name: "missing probe timeout", old: "  ping_timeout: 3s\n"},
		{name: "nonpositive probe timeout", old: "ping_timeout: 3s", new: "ping_timeout: 0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := strings.Replace(string(data), tt.old, tt.new, 1)
			if content == string(data) {
				t.Fatal("config fixture did not change")
			}

			path := filepath.Join(t.TempDir(), "controller-manager.yaml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			if _, err := loadConfig(path); err == nil {
				t.Errorf("loadConfig(%s) succeeded, want configuration rejected before startup", tt.name)
			}
		})
	}
}

func TestLoadConfigRejectsMissingPostgres(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller-manager.yaml")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := loadConfig(path); err == nil {
		t.Error("loadConfig(missing PostgreSQL) error = nil, want validation error")
	}
}

func TestLoadConfigDiscoverySecurity(t *testing.T) {
	base, err := os.ReadFile("../../configs/controller-manager.yaml")
	if err != nil {
		t.Fatalf("read controller config fixture: %v", err)
	}

	security := `discovery_security:
  certificate_file: /certs/controller.pem
  private_key_file: /certs/controller-key.pem
  client_ca_file: /certs/clients-ca.pem
  clients:
    envoy.ingate.internal: envoy
    ai-proxy.ingate.internal: ai-proxy
`
	for _, tt := range []struct {
		name, configuration string
		valid               bool
	}{
		{name: "explicit identities", configuration: security, valid: true},
		{name: "missing client CA", configuration: strings.ReplaceAll(security, "  client_ca_file: /certs/clients-ca.pem\n", "")},
		{name: "unknown role", configuration: strings.ReplaceAll(security, ": ai-proxy", ": administrator")},
		{name: "noncanonical identity", configuration: strings.ReplaceAll(security, "envoy.ingate.internal:", "Envoy.ingate.internal:")},
		{name: "wildcard identity", configuration: strings.ReplaceAll(security, "envoy.ingate.internal:", "'*.ingate.internal':")},
		{name: "empty identities", configuration: strings.ReplaceAll(security, "    envoy.ingate.internal: envoy\n    ai-proxy.ingate.internal: ai-proxy\n", "    {}\n")},
		{name: "duplicate identity", configuration: security + "    envoy.ingate.internal: ai-proxy\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "controller.yaml")
			if err := os.WriteFile(path, append(base, []byte("\n"+tt.configuration)...), 0600); err != nil {
				t.Fatalf("write test controller config: %v", err)
			}

			config, err := loadConfig(path)
			if !tt.valid {
				if err == nil {
					t.Fatal("loadConfig(invalid discovery security) succeeded")
				}

				return
			}

			if err != nil {
				t.Fatalf("loadConfig(valid discovery security): %v", err)
			}

			if got := config.GetDiscoverySecurity().GetClients()["ai-proxy.ingate.internal"]; got != "ai-proxy" {
				t.Errorf("AI Proxy identity role = %q, want ai-proxy", got)
			}
		})
	}
}

func TestBuildConfigRegistersExternalTypesAndSockets(t *testing.T) {
	kubeconfigPath := writeTestKubeconfig(t)
	bootstrap := &conf.Bootstrap{
		ApiServer: &conf.APIServer{Kubeconfig: kubeconfigPath},
		Dataplane: &conf.Dataplane{
			AiIngressSocket: "/run/ingate/ingress.sock",
			AiEgressSocket:  "/run/ingate/egress.sock",
			AccessLogSocket: "/run/ingate/als.sock",
			PolicySocket:    "/run/ingate/policy.sock",
		},
	}

	config, err := buildConfig(bootstrap)
	if err != nil {
		t.Fatalf("buildConfig() error = %v, want nil", err)
	}

	if config.XDSBindAddress != defaultXDSBindAddress ||
		config.AIIngressSocket != "/run/ingate/ingress.sock" ||
		config.AIEgressSocket != "/run/ingate/egress.sock" ||
		config.AccessLogSocket != "/run/ingate/als.sock" ||
		config.PolicySocket != "/run/ingate/policy.sock" {
		t.Errorf("buildConfig() sockets/xDS = %+v", config)
	}

	for _, kind := range []schema.GroupVersionKind{
		corev1.SchemeGroupVersion.WithKind("Namespace"),
		corev1.SchemeGroupVersion.WithKind("NamespaceList"),
		corev1.SchemeGroupVersion.WithKind("ConfigMap"),
		corev1.SchemeGroupVersion.WithKind("ConfigMapList"),
		gatewayv1alpha1.SchemeGroupVersion.WithKind("Gateway"),
	} {
		if !config.ManagerOptions.Scheme.Recognizes(kind) {
			t.Errorf("buildConfig() Scheme.Recognizes(%s) = false, want true", kind)
		}
	}

	internalNamespace := corev1.SchemeGroupVersion.WithKind("Namespace")
	internalNamespace.Version = runtime.APIVersionInternal
	if config.ManagerOptions.Scheme.Recognizes(internalNamespace) {
		t.Errorf("buildConfig() Scheme.Recognizes(%s) = true, want external types only", internalNamespace)
	}
}

func TestBuildConfigRejectsBlankBindAddress(t *testing.T) {
	bootstrap := &conf.Bootstrap{
		Server:    &conf.Server{XdsBindAddress: " \t"},
		ApiServer: &conf.APIServer{Kubeconfig: writeTestKubeconfig(t)},
	}

	if config, err := buildConfig(bootstrap); err == nil || config != nil {
		t.Errorf("buildConfig(blank xDS address) = (%v, %v), want error", config, err)
	}
}

func TestValidateSockets(t *testing.T) {
	for _, tt := range []struct {
		name    string
		ingress string
		egress  string
		als     string
		policy  string
		wantErr string
	}{
		{name: "none"},
		{name: "all distinct", ingress: "/run/ingate/in.sock", egress: "/run/ingate/out.sock", als: "/run/ingate/als.sock", policy: "/run/ingate/policy.sock"},
		{name: "relative ingress", ingress: "in.sock", wantErr: "absolute path"},
		{name: "relative egress", egress: "out.sock", wantErr: "absolute path"},
		{name: "relative policy", policy: "policy.sock", wantErr: "policy socket must be an absolute path"},
		{name: "same ingress and egress", ingress: "/run/ingate/ai.sock", egress: "/run/ingate/./ai.sock", wantErr: "must differ"},
		{name: "same als and policy", als: "/run/ingate/policy.sock", policy: "/run/ingate/policy.sock", wantErr: "access log and policy sockets must differ"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSockets(tt.ingress, tt.egress, tt.als, tt.policy)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateSockets() error = %v, want nil", err)
				}

				return
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validateSockets() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func writeTestKubeconfig(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "kubeconfig")
	kubeconfig := clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"ingate": {Server: "https://127.0.0.1:6443"}},
		Contexts:       map[string]*clientcmdapi.Context{"ingate": {Cluster: "ingate"}},
		CurrentContext: "ingate",
	}
	if err := clientcmd.WriteToFile(kubeconfig, path); err != nil {
		t.Fatalf("WriteToFile(temporary kubeconfig) error = %v", err)
	}

	return path
}
