package clickhouse

import (
	"strings"
	"testing"
)

func TestOpenAcceptsValidConfigWithoutNetworkProbe(t *testing.T) {
	conn, err := Open(Config{
		Addresses: []string{"127.0.0.1:19000"},
		Database:  "ingate",
		Username:  "ingate_reader",
		Password:  "secret",
		TLS:       true,
	})
	if err != nil {
		t.Fatalf("Open() error = %v, want nil", err)
	}

	if err := conn.Close(); err != nil {
		t.Errorf("Close() error = %v, want nil", err)
	}
}

func TestOpenRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr string
	}{
		{
			name:    "empty config",
			config:  Config{},
			wantErr: "addresses are required",
		},
		{
			name:    "missing addresses",
			config:  Config{Database: "ingate"},
			wantErr: "addresses are required",
		},
		{
			name:    "blank address entry",
			config:  Config{Addresses: []string{"127.0.0.1:9000", " "}, Database: "ingate"},
			wantErr: "address at index 1 is empty",
		},
		{
			name:    "missing database",
			config:  Config{Addresses: []string{"127.0.0.1:9000"}},
			wantErr: "database is required",
		},
		{
			name:    "blank database",
			config:  Config{Addresses: []string{"127.0.0.1:9000"}, Database: "  "},
			wantErr: "database is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := Open(tt.config)
			if conn != nil {
				if closeErr := conn.Close(); closeErr != nil {
					t.Errorf("Close() error = %v, want nil", closeErr)
				}

				t.Error("Open() conn is not nil, want nil")
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Open() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
