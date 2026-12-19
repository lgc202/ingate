package postgres

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestOpenDoesNotDialDatabaseAndAppliesPoolConfig(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v, want nil", err)
	}

	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("listener.Close() error = %v, want nil", err)
	}

	pool, err := Open(t.Context(), Config{
		DSN:                   "postgres://ingate:secret@" + addr + "/ingate?sslmode=disable",
		MaxConnections:        12,
		MinConnections:        0,
		ConnectionMaxLifetime: 30 * time.Minute,
		ConnectionMaxIdleTime: 5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("Open(closed port) error = %v, want nil before startup probe", err)
	}

	defer pool.Close()

	cfg := pool.Config()
	if cfg.MaxConns != 12 || cfg.MinConns != 0 || cfg.MaxConnLifetime != 30*time.Minute || cfg.MaxConnIdleTime != 5*time.Minute {
		t.Errorf("pool config = (%d, %d, %v, %v), want (12, 0, 30m, 5m)", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime, cfg.MaxConnIdleTime)
	}
}

func TestOpenRejectsInvalidConfig(t *testing.T) {
	validDSN := "postgres://ingate:secret@127.0.0.1:5432/ingate?sslmode=disable"
	tests := []struct {
		name    string
		config  Config
		wantErr string
	}{
		{
			name:    "empty config",
			config:  Config{},
			wantErr: "DSN is required",
		},
		{
			name: "invalid DSN",
			config: Config{
				DSN:                   "://bad-dsn",
				MaxConnections:        4,
				ConnectionMaxLifetime: time.Minute,
				ConnectionMaxIdleTime: time.Minute,
			},
			wantErr: "parse PostgreSQL DSN",
		},
		{
			name: "nonpositive max connections",
			config: Config{
				DSN:                   validDSN,
				MaxConnections:        0,
				ConnectionMaxLifetime: time.Minute,
				ConnectionMaxIdleTime: time.Minute,
			},
			wantErr: "max connections must be positive",
		},
		{
			name: "negative min connections",
			config: Config{
				DSN:                   validDSN,
				MaxConnections:        4,
				MinConnections:        -1,
				ConnectionMaxLifetime: time.Minute,
				ConnectionMaxIdleTime: time.Minute,
			},
			wantErr: "min connections must not be negative",
		},
		{
			name: "min exceeds max connections",
			config: Config{
				DSN:                   validDSN,
				MaxConnections:        4,
				MinConnections:        5,
				ConnectionMaxLifetime: time.Minute,
				ConnectionMaxIdleTime: time.Minute,
			},
			wantErr: "min connections must not exceed max connections",
		},
		{
			name: "nonpositive lifetime",
			config: Config{
				DSN:                   validDSN,
				MaxConnections:        4,
				ConnectionMaxLifetime: 0,
				ConnectionMaxIdleTime: time.Minute,
			},
			wantErr: "connection max lifetime must be positive",
		},
		{
			name: "nonpositive idle time",
			config: Config{
				DSN:                   validDSN,
				MaxConnections:        4,
				ConnectionMaxLifetime: time.Minute,
				ConnectionMaxIdleTime: 0,
			},
			wantErr: "connection max idle time must be positive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, err := Open(t.Context(), tt.config)
			if pool != nil {
				pool.Close()
				t.Error("Open() pool is not nil, want nil")
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Open() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestParseConfigRejectsEmptyAndInvalidDSN(t *testing.T) {
	if _, err := ParseConfig(""); err == nil {
		t.Error("ParseConfig(empty) error = nil, want error")
	}

	if _, err := ParseConfig("://bad-dsn"); err == nil || !strings.Contains(err.Error(), "parse PostgreSQL DSN") {
		t.Errorf("ParseConfig(bad) error = %v, want parse PostgreSQL DSN error", err)
	}

	cfg, err := ParseConfig("postgres://ingate:secret@127.0.0.1:5432/ingate?sslmode=disable")
	if err != nil {
		t.Fatalf("ParseConfig(valid) error = %v, want nil", err)
	}

	if cfg.Host != "127.0.0.1" || cfg.Port != 5432 || cfg.Database != "ingate" {
		t.Errorf("ParseConfig(valid) = (%q, %d, %q), want (127.0.0.1, 5432, ingate)", cfg.Host, cfg.Port, cfg.Database)
	}
}
