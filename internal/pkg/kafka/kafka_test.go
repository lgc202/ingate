package kafka

import (
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

func TestOptionsAcceptsValidConfig(t *testing.T) {
	tests := []struct {
		name   string
		config *pkgconf.Kafka
	}{
		{
			name:   "plain brokers",
			config: &pkgconf.Kafka{Brokers: []string{"127.0.0.1:9092"}},
		},
		{
			name: "TLS with SCRAM auth",
			config: &pkgconf.Kafka{
				Brokers:  []string{"kafka-1:9093", "kafka-2:9093"},
				Tls:      true,
				Username: "ingate",
				Password: "secret",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			options, err := Options(tt.config)
			if err != nil {
				t.Fatalf("Options() error = %v, want nil", err)
			}

			client, err := kgo.NewClient(options...)
			if err != nil {
				t.Fatalf("kgo.NewClient() error = %v, want nil", err)
			}

			client.Close()
		})
	}
}

func TestOptionsRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  *pkgconf.Kafka
		wantErr string
	}{
		{
			name:    "nil config",
			config:  nil,
			wantErr: "brokers are required",
		},
		{
			name:    "empty brokers",
			config:  &pkgconf.Kafka{},
			wantErr: "brokers are required",
		},
		{
			name:    "blank broker entry",
			config:  &pkgconf.Kafka{Brokers: []string{"127.0.0.1:9092", "  "}},
			wantErr: "broker at index 1 is empty",
		},
		{
			name:    "username without password",
			config:  &pkgconf.Kafka{Brokers: []string{"127.0.0.1:9092"}, Username: "ingate"},
			wantErr: "username and password must be configured together",
		},
		{
			name:    "password without username",
			config:  &pkgconf.Kafka{Brokers: []string{"127.0.0.1:9092"}, Password: "secret"},
			wantErr: "username and password must be configured together",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			options, err := Options(tt.config)
			if options != nil {
				t.Errorf("Options() = %v, want nil", options)
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Options() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
