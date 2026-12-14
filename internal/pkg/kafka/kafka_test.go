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

			producerOpts, err := ProducerOptions(tt.config)
			if err != nil {
				t.Fatalf("ProducerOptions() error = %v, want nil", err)
			}

			producer, err := kgo.NewClient(producerOpts...)
			if err != nil {
				t.Fatalf("kgo.NewClient(ProducerOptions) error = %v, want nil", err)
			}

			producer.Close()
		})
	}
}

func TestBuildCreateTopicsRequestDefaultsReplicationFactor(t *testing.T) {
	req := buildCreateTopicsRequest([]TopicSpec{
		{
			Name:       "ingate.access-logs.v1",
			Partitions: 4,
			Configs:    map[string]string{"cleanup.policy": "delete", "retention.ms": "3600000"},
		},
		{
			Name:              "ingate.access-logs.dlq.v1",
			Partitions:        1,
			ReplicationFactor: 3,
		},
	})
	if len(req.Topics) != 2 {
		t.Fatalf("len(Topics) = %d, want 2", len(req.Topics))
	}

	if req.Topics[0].NumPartitions != 4 || req.Topics[0].ReplicationFactor != -1 || len(req.Topics[0].Configs) != 2 {
		t.Errorf("first topic = %+v, want 4 partitions, -1 replication, 2 configs", req.Topics[0])
	}

	if req.Topics[1].NumPartitions != 1 || req.Topics[1].ReplicationFactor != 3 {
		t.Errorf("second topic = %+v, want 1 partition, 3 replication", req.Topics[1])
	}
}

func TestEnsureTopicsRejectsInvalidConfig(t *testing.T) {
	err := EnsureTopics(t.Context(), &pkgconf.Kafka{}, []TopicSpec{{Name: "test", Partitions: 1}})
	if err == nil || !strings.Contains(err.Error(), "brokers are required") {
		t.Errorf("EnsureTopics(invalid) error = %v, want brokers required", err)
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
