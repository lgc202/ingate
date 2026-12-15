package adminapi

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lgc202/ingate/internal/adminapi/server"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/apiclient"
)

func TestNewHTTPServerAssemblesHandlerAndAddress(t *testing.T) {
	config, err := loadConfig("../../configs/admin-api.yaml")
	if err != nil {
		t.Fatalf("loadConfig(example) error = %v, want nil", err)
	}

	apiServer, err := apiclient.New(writeTestKubeconfig(t), componentName)
	if err != nil {
		t.Fatalf("apiclient.New(test kubeconfig) error = %v, want nil", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil)).With("service", componentName)
	services := service.NewSet(store.NewSet(store.SetDeps{
		Gateway:  apiServer.Gateway,
		Core:     apiServer.Core,
		Metadata: apiServer.Metadata,
	}))
	srv := server.NewHTTPServer(config.GetServer().GetHttp(), services, logger)
	if got, want := srv.Addr(), config.GetServer().GetHttp().GetAddr(); got != want {
		t.Errorf("server.NewHTTPServer().Addr() = %q, want %q", got, want)
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/v1/accounts/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated /accounts/me status = %d, want 401", rec.Code)
	}
}

func TestRunPreservesStartupError(t *testing.T) {
	data, err := os.ReadFile("../../configs/admin-api.yaml")
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}

	data = bytes.Replace(data, []byte("postgres://ingate:change-me@127.0.0.1:5432/ingate?sslmode=disable"), []byte("://invalid-dsn"), 1)
	data = bytes.Replace(data, []byte("/etc/ingate/admin-api.kubeconfig"), []byte(writeTestKubeconfig(t)), 1)
	path := filepath.Join(t.TempDir(), "admin-api.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write failed startup config: %v", err)
	}

	if err := Run(t.Context(), path); err == nil || !strings.Contains(err.Error(), "parse PostgreSQL DSN") {
		t.Errorf("Run(invalid DSN) error = %v, want parse PostgreSQL DSN error", err)
	}
}

func TestRunRejectsKubeconfigBeforeOpeningDatabase(t *testing.T) {
	data, err := os.ReadFile("../../configs/admin-api.yaml")
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "missing.kubeconfig")
	data = bytes.Replace(data, []byte("/etc/ingate/admin-api.kubeconfig"), []byte(missing), 1)
	// 即使启动顺序回归，也只会遇到 DSN 解析错误，不会连接真实数据库。
	data = bytes.Replace(data, []byte("postgres://ingate:change-me@127.0.0.1:5432/ingate?sslmode=disable"), []byte("://invalid-dsn"), 1)
	configFile := filepath.Join(t.TempDir(), "admin-api.yaml")
	if err := os.WriteFile(configFile, data, 0o600); err != nil {
		t.Fatalf("write failed startup config: %v", err)
	}

	if err := Run(t.Context(), configFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Run(missing kubeconfig) error = %v, want file error before PostgreSQL initialization", err)
	}
}

func writeTestKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	data := `apiVersion: v1
kind: Config
clusters:
  - name: test
    cluster:
      server: https://127.0.0.1:1
contexts:
  - name: test
    context:
      cluster: test
current-context: test
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write test kubeconfig: %v", err)
	}

	return path
}
