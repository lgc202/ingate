package conf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestLoadYAMLProtoWrapsDecodeErrors(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		dst    proto.Message
		stage  string
		detail string
	}{
		{
			name:  "duplicate YAML key",
			input: "db: 1\ndb: 2\n",
			dst:   new(Redis), stage: "decode YAML config", detail: "already set",
		},
		{
			name:  "malformed YAML",
			input: "password: 'unterminated",
			dst:   new(Redis), stage: "decode YAML config", detail: "unexpected end of stream",
		},
		{
			name:  "unknown key in ProtoJSON",
			input: "unexpected_key: true\n",
			dst:   new(Redis), stage: "unmarshal config", detail: "unexpected_key",
		},
		{
			name:  "invalid duration",
			input: "ping_timeout: not-a-duration\n",
			dst:   new(Postgres), stage: "unmarshal config", detail: "not-a-duration",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.input)

			err := LoadYAMLProto(path, tt.dst)

			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tt.stage) {
				t.Fatalf("LoadYAMLProto() should report %s and the config path", tt.stage)
			}

			if cause := errors.Unwrap(err); cause == nil || !strings.Contains(cause.Error(), tt.detail) {
				t.Errorf("LoadYAMLProto() cause = %v, want detail %q", cause, tt.detail)
			}
		})
	}
}

func TestLoadYAMLProtoValidatesRedisTopology(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "single node", input: "addrs: [redis:6379]\ndb: 2\n"},
		{name: "default pool size", input: "addrs: [redis:6379]\nmin_idle_conns: 2\n"},
		{name: "idle connections match pool", input: "addrs: [redis:6379]\npool_size: 2\nmin_idle_conns: 2\n"},
		{name: "idle connections exceed pool", input: "addrs: [redis:6379]\npool_size: 1\nmin_idle_conns: 2\n", wantErr: "min_idle_conns must not exceed pool_size"},
		{name: "blank address", input: "addrs: [redis:6379, ' \u00a0']\n", wantErr: "Redis addresses must not be blank"},
		{name: "sentinel failover with nonzero db", input: "addrs: [sentinel:26379]\nmaster_name: primary\nis_cluster_mode: true\ndb: 2\n"},
		{name: "tls with server name", input: "addrs: [redis:6379]\ntls_server_name: redis.example\ntls: true\n"},
		{name: "explicit cluster with nonzero db", input: "addrs: [redis:6379]\nis_cluster_mode: true\ndb: 2\n", wantErr: "cluster requires db 0"},
		{name: "implicit cluster with nonzero db", input: "addrs: [redis1:6379, redis2:6379]\ndb: 2\n", wantErr: "cluster requires db 0"},
		{name: "sentinel username without master", input: "addrs: [redis:6379]\nsentinel_username: admin\n", wantErr: "sentinel credentials require master_name"},
		{name: "sentinel password without master", input: "addrs: [redis:6379]\nsentinel_password: test-password\n", wantErr: "sentinel credentials require master_name"},
		{name: "server name without tls", input: "addrs: [redis:6379]\ntls_server_name: redis.example\n", wantErr: "tls_server_name requires tls"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.input+"ping_timeout: 3s\n")
			config := new(Redis)

			err := LoadYAMLProto(path, config)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("LoadYAMLProto() = %v, want valid Redis configuration", err)
				}

				return
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("LoadYAMLProto() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func writeConfig(t *testing.T, input string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "conf.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLoadYAMLProtoValidatesKafkaAndClickHouse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		dst     func() proto.Message
		wantErr string
	}{
		{
			name:  "valid kafka",
			input: "brokers: [kafka:9092]\nusername: ingate\npassword: secret\n",
			dst:   func() proto.Message { return new(Kafka) },
		},
		{
			name:    "kafka blank broker",
			input:   "brokers: [kafka:9092, '  ']\n",
			dst:     func() proto.Message { return new(Kafka) },
			wantErr: "Kafka brokers must not be blank",
		},
		{
			name:    "kafka username without password",
			input:   "brokers: [kafka:9092]\nusername: ingate\n",
			dst:     func() proto.Message { return new(Kafka) },
			wantErr: "Kafka username and password must be configured together",
		},
		{
			name:    "kafka password without username",
			input:   "brokers: [kafka:9092]\npassword: secret\n",
			dst:     func() proto.Message { return new(Kafka) },
			wantErr: "Kafka username and password must be configured together",
		},
		{
			name:  "valid clickhouse",
			input: "addresses: [clickhouse:9000]\ndatabase: ingate\n",
			dst:   func() proto.Message { return new(ClickHouse) },
		},
		{
			name:    "clickhouse blank address",
			input:   "addresses: [clickhouse:9000, '  ']\ndatabase: ingate\n",
			dst:     func() proto.Message { return new(ClickHouse) },
			wantErr: "ClickHouse addresses must not be blank",
		},
		{
			name:    "clickhouse blank database",
			input:   "addresses: [clickhouse:9000]\ndatabase: '  '\n",
			dst:     func() proto.Message { return new(ClickHouse) },
			wantErr: "ClickHouse database must not be blank",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := LoadYAMLProto(writeConfig(t, tt.input), tt.dst())
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("LoadYAMLProto() = %v, want valid config", err)
				}

				return
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("LoadYAMLProto() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
