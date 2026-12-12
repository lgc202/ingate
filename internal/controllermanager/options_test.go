package controllermanager

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestOptionsConfigRegistersExternalTypes(t *testing.T) {
	options := NewOptions()
	options.AIIngressSocket = "/run/ingate/ingress.sock"
	options.AIEgressSocket = "/run/ingate/egress.sock"
	options.PolicyRLSSocket = "/run/ingate/policy-rls.sock"
	options.Kubeconfig = filepath.Join(t.TempDir(), "kubeconfig")
	kubeconfig := clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"ingate": {Server: "https://127.0.0.1:6443"}},
		Contexts:       map[string]*clientcmdapi.Context{"ingate": {Cluster: "ingate"}},
		CurrentContext: "ingate",
	}
	if err := clientcmd.WriteToFile(kubeconfig, options.Kubeconfig); err != nil {
		t.Fatalf("WriteToFile(temporary kubeconfig) error = %v, want nil", err)
	}

	config, err := options.Config()
	if err != nil {
		t.Fatalf("Options.Config(temporary kubeconfig) error = %v, want nil", err)
	}

	if config.AIEgressSocket != options.AIEgressSocket {
		t.Errorf("Options.Config() AIEgressSocket = %q, want %q", config.AIEgressSocket, options.AIEgressSocket)
	}

	if config.AIIngressSocket != options.AIIngressSocket {
		t.Errorf("Options.Config() AIIngressSocket = %q, want %q", config.AIIngressSocket, options.AIIngressSocket)
	}

	if config.PolicyRLSSocket != options.PolicyRLSSocket {
		t.Errorf("Options.Config() PolicyRLSSocket = %q, want %q", config.PolicyRLSSocket, options.PolicyRLSSocket)
	}

	for _, kind := range []schema.GroupVersionKind{
		corev1.SchemeGroupVersion.WithKind("Namespace"),
		corev1.SchemeGroupVersion.WithKind("NamespaceList"),
		corev1.SchemeGroupVersion.WithKind("ConfigMap"),
		corev1.SchemeGroupVersion.WithKind("ConfigMapList"),
		gatewayv1alpha1.SchemeGroupVersion.WithKind("Gateway"),
	} {
		if !config.ManagerOptions.Scheme.Recognizes(kind) {
			t.Errorf("Options.Config() Scheme.Recognizes(%s) = false, want true", kind)
		}
	}

	internalNamespace := corev1.SchemeGroupVersion.WithKind("Namespace")
	internalNamespace.Version = runtime.APIVersionInternal
	if config.ManagerOptions.Scheme.Recognizes(internalNamespace) {
		t.Errorf("Options.Config() Scheme.Recognizes(%s) = true, want external types only", internalNamespace)
	}
}

func TestOptionsPolicyRLSSocket(t *testing.T) {
	options := NewOptions()
	options.AIEgressSocket = "/run/ingate/egress.sock"
	flags := pflag.NewFlagSet(componentName, pflag.ContinueOnError)
	options.AddFlags(flags)

	if err := flags.Parse([]string{"--policy-rls-socket=/run/ingate/policy-rls.sock"}); err != nil {
		t.Fatalf("Parse(--policy-rls-socket) error = %v, want nil", err)
	}

	if options.PolicyRLSSocket != "/run/ingate/policy-rls.sock" {
		t.Errorf("Parse(--policy-rls-socket) = %q, want /run/ingate/policy-rls.sock", options.PolicyRLSSocket)
	}
}

func TestManagerRejectsInvalidPolicyRLSSocketBeforeSetup(t *testing.T) {
	for _, socket := range []string{"policy-rls.sock", "/run/ingate/./egress.sock"} {
		config := Config{PolicyRLSSocket: socket, AIEgressSocket: "/run/ingate/egress.sock"}

		manager, err := config.New(nil)

		if manager != nil || err == nil || !strings.Contains(err.Error(), "policy RLS") {
			t.Errorf("Config.New(policy socket %q) = (%v, %v), want policy RLS error", socket, manager, err)
		}
	}
}

func TestOptionsAISockets(t *testing.T) {
	options := NewOptions()
	flags := pflag.NewFlagSet(componentName, pflag.ContinueOnError)
	options.AddFlags(flags)

	err := flags.Parse([]string{"--ai-ingress-socket=/run/ingate/ingress.sock", "--ai-egress-socket=/run/ingate/egress.sock"})
	if err != nil || options.AIEgressSocket != "/run/ingate/egress.sock" {
		t.Errorf("Parse(AI socket) = (%q, %v), want configured absolute path", options.AIEgressSocket, err)
	}

	if options.AIIngressSocket != "/run/ingate/ingress.sock" {
		t.Errorf("Parse(AI socket) ingress = %q, want configured absolute path", options.AIIngressSocket)
	}
}

func TestOptionsConfigRejectsEmptyXDSAddress(t *testing.T) {
	options := NewOptions()
	options.Kubeconfig = filepath.Join(t.TempDir(), "kubeconfig")
	kubeconfig := clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"ingate": {Server: "https://127.0.0.1:6443"}},
		Contexts:       map[string]*clientcmdapi.Context{"ingate": {Cluster: "ingate"}},
		CurrentContext: "ingate",
	}
	if err := clientcmd.WriteToFile(kubeconfig, options.Kubeconfig); err != nil {
		t.Fatalf("WriteToFile(temporary kubeconfig) error = %v, want nil", err)
	}

	for _, address := range []string{"", " \t"} {
		options.XDSBindAddress = address

		config, err := options.Config()

		if err == nil || config != nil {
			t.Errorf("Options.Config(xDS address %q) config nil/error = %t/%v, want true and validation error", address, config == nil, err)
		}
	}
}

func TestValidateSockets(t *testing.T) {
	for _, tt := range []struct {
		name    string
		ingress string
		egress  string
		wantErr bool
	}{
		{name: "no models"},
		{name: "separate paths", ingress: "/run/ingate/in.sock", egress: "/run/ingate/out.sock"},
		{name: "relative ingress", ingress: "in.sock", wantErr: true},
		{name: "relative egress", egress: "out.sock", wantErr: true},
		{name: "same path", ingress: "/run/ingate/ai.sock", egress: "/run/ingate/./ai.sock", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSockets(tt.ingress, tt.egress, "", "")

			if (err != nil) != tt.wantErr {
				t.Errorf("validateSockets(%q, %q) error = %v, want error %t", tt.ingress, tt.egress, err, tt.wantErr)
			}
		})
	}
}

func TestManagerRejectsInvalidAccessLogSocketBeforeSetup(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: "relative.sock", want: "absolute path"},
		{path: "/run/ingate/./ingress.sock", want: "AI ingress and access log sockets must differ"},
		{path: "/run/ingate/policy.sock", want: "access log and policy RLS sockets must differ"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			config := Config{
				AIIngressSocket: "/run/ingate/ingress.sock",
				AccessLogSocket: tt.path,
				PolicyRLSSocket: "/run/ingate/policy.sock",
			}

			_, err := config.New(nil)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("New() error = %v, want %q", err, tt.want)
			}
		})
	}
}
