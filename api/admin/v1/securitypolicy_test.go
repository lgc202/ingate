package v1_test

import (
	"errors"
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestMCPBackendRequestValidation(t *testing.T) {
	for _, tt := range []struct {
		name      string
		path      *string
		header    string
		prefix    *string
		secret    string
		wantError bool
	}{
		{name: "omitted"},
		{name: "explicit empty prefix", prefix: proto.String("")},
		{name: "explicit path and prefix", path: proto.String("/tools/mcp/"), prefix: proto.String("Token ")},
		{name: "explicit empty path", path: proto.String(""), wantError: true},
		{name: "invalid prefix", prefix: proto.String("Token\n"), wantError: true},
		{name: "maximum header and prefix lengths", header: strings.Repeat("X", 128), prefix: proto.String(strings.Repeat("A", 64))},
		{name: "header too long", header: strings.Repeat("X", 129), wantError: true},
		{name: "prefix too long", prefix: proto.String(strings.Repeat("A", 65)), wantError: true},
		{name: "invalid header token", header: "X API Key", wantError: true},
		{name: "invalid secret name", secret: "team/key", wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			secret := tt.secret
			if secret == "" {
				secret = "tools.key"
			}

			request := &adminv1.CreateMCPBackendRequest{
				Namespace:  "team-a",
				BackendRef: &adminv1.BackendReference{Name: "network"},
				Path:       tt.path,
				SecurityPolicy: &adminv1.UpstreamSecurityPolicy{
					Type: "APIKey",
					ApiKey: &adminv1.UpstreamAPIKeyAuth{
						SecretRef: &adminv1.LocalSecretReference{Name: secret},
						Header:    tt.header,
						Prefix:    tt.prefix,
					},
				},
			}

			encoded, err := protojson.Marshal(request)
			if err != nil {
				t.Fatalf("Marshal(CreateMCPBackendRequest) error = %v, want nil", err)
			}

			var decoded adminv1.CreateMCPBackendRequest
			if err := protojson.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal(CreateMCPBackendRequest) error = %v, want nil", err)
			}

			if !proto.Equal(request, &decoded) {
				t.Errorf("CreateMCPBackendRequest round trip = %v, want %v", &decoded, request)
			}

			err = protovalidate.Validate(&decoded)
			_, invalid := errors.AsType[*protovalidate.ValidationError](err)
			if (tt.wantError && !invalid) || (!tt.wantError && err != nil) {
				t.Errorf("Validate(CreateMCPBackendRequest) error = %v, want validation error presence %t", err, tt.wantError)
			}

			// Kubernetes validation 拥有字段语义，这里对照两个入口共享的结构约束。
			backend := &gateway.MCPBackend{
				ObjectMeta: metav1.ObjectMeta{Name: "tools", Namespace: "team-a"},
				Spec: gateway.MCPBackendSpec{
					BackendRef: gateway.BackendReference{Name: "network"},
					Path:       tt.path,
					SecurityPolicy: &gateway.UpstreamSecurityPolicy{
						Type: gateway.UpstreamSecurityPolicyTypeAPIKey,
						APIKey: &gateway.UpstreamAPIKeyAuth{
							SecretRef: gateway.LocalSecretReference{Name: secret},
							Header:    tt.header,
							Prefix:    tt.prefix,
						},
					},
				},
			}
			if errs := gatewayvalidation.ValidateMCPBackend(backend); (len(errs) != 0) != tt.wantError {
				t.Errorf("ValidateMCPBackend() errors = %v, want validation error presence %t", errs, tt.wantError)
			}
		})
	}
}
