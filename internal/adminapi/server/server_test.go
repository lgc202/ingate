package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/pashagolub/pgxmock/v5"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
)

func TestRouterRegistersAllAdminRoutes(t *testing.T) {
	engine := newRouter(&service.Set{}, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
	routes := engine.Routes()
	if len(routes) != 64 {
		t.Errorf("registered route count = %d, want 64", len(routes))
	}

	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		seen[route.Method+" "+route.Path] = true
	}

	for _, want := range []string{
		"GET /healthz",
		"POST /api/admin/v1/auth/login",
		"POST /api/admin/v1/accounts/me:changePassword",
		"POST /api/admin/v1/namespaces/:namespace/ai-backends/:name/discover-models",
		"POST /api/admin/v1/namespaces/:namespace/mcp-backends/:name/discover-tools",
	} {
		if !seen[want] {
			t.Errorf("missing expected route %q", want)
		}
	}

	healthRec := httptest.NewRecorder()
	engine.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if healthRec.Code != http.StatusOK || strings.TrimSpace(healthRec.Body.String()) != `{"status":"ok"}` {
		t.Errorf("GET /healthz = %d %s, want 200 {\"status\":\"ok\"}", healthRec.Code, healthRec.Body.String())
	}
}

func TestBusinessHTTPDoesNotExposeDefaultMux(t *testing.T) {
	previous := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = previous })

	calls := 0
	http.HandleFunc("/unintended-debug/", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	})

	httpHandler := newRouter(&service.Set{}, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	httpHandler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/unintended-debug/", nil))

	if response.Code != http.StatusNotFound || calls != 0 {
		t.Errorf("unregistered business path = status %d/default mux calls %d, want 404/0", response.Code, calls)
	}
}

func TestBrowserLoginAndLogoutCookieLifecycle(t *testing.T) {
	mock, err := pgxmock.NewPool()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		mock.Close()
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})

	redisServer := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	hash, err := bcrypt.GenerateFromPassword([]byte("secret-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	expectLoginQuery := func() {
		mock.ExpectQuery("SELECT id, username, password_hash, session_version, created_at, updated_at FROM accounts").
			WithArgs("admin").
			WillReturnRows(pgxmock.NewRows([]string{"id", "username", "password_hash", "session_version", "created_at", "updated_at"}).
				AddRow(int64(1), "admin", string(hash), int64(3), now, now))
	}

	sessions := store.NewSessions(client)
	accounts := service.NewAccount(store.NewAccounts(mock, sessions), sessions)
	httpHandler := newRouter(&service.Set{Account: accounts}, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 浏览器登录：写入 HttpOnly Cookie 且隐藏正文中的 sessionToken。
	expectLoginQuery()
	loginReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/admin/v1/auth/login", strings.NewReader(`{"username":"admin","password":"secret-password"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", "http://127.0.0.1:5173")
	loginReq.Header.Set("X-Ingate-Browser", "1")
	loginRec := httptest.NewRecorder()
	httpHandler.ServeHTTP(loginRec, loginReq)

	if loginRec.Code != http.StatusOK {
		t.Fatalf("browser login status = %d, want 200; body = %s", loginRec.Code, loginRec.Body.String())
	}

	var browserBody struct {
		SessionToken string `json:"sessionToken"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &browserBody); err != nil {
		t.Fatalf("decode browser login body: %v", err)
	}

	if browserBody.SessionToken != "" {
		t.Errorf("browser login exposed sessionToken = %q, want empty", browserBody.SessionToken)
	}

	cookies := loginRec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ingate_session" || cookies[0].Value == "" ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode ||
		cookies[0].Path != "/api/admin/v1" {
		t.Fatalf("browser login cookies = %v, want secure HttpOnly SameSiteStrict session cookie", cookies)
	}

	// 浏览器登出：使用 Cookie 认证并清除 Cookie。
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT session_version FROM accounts").
		WithArgs(int64(1)).
		WillReturnRows(pgxmock.NewRows([]string{"session_version"}).AddRow(int64(3)))
	mock.ExpectCommit()

	logoutReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/admin/v1/auth/logout", strings.NewReader(`{}`))
	logoutReq.Header.Set("Content-Type", "application/json")
	logoutReq.Header.Set("Origin", "http://127.0.0.1:5173")
	logoutReq.Header.Set("X-Ingate-Browser", "1")
	logoutReq.AddCookie(cookies[0])
	logoutRec := httptest.NewRecorder()
	httpHandler.ServeHTTP(logoutRec, logoutReq)

	if logoutRec.Code != http.StatusOK {
		t.Fatalf("browser logout status = %d, want 200; body = %s", logoutRec.Code, logoutRec.Body.String())
	}

	logoutCookies := logoutRec.Result().Cookies()
	if len(logoutCookies) != 1 || logoutCookies[0].MaxAge != -1 {
		t.Errorf("browser logout cookies = %v, want expired cookie", logoutCookies)
	}

	// 非浏览器客户端登录：返回 sessionToken 且不设置 Cookie。
	expectLoginQuery()
	cliReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8000/api/admin/v1/auth/login", strings.NewReader(`{"username":"admin","password":"secret-password"}`))
	cliReq.Header.Set("Content-Type", "application/json")
	cliRec := httptest.NewRecorder()
	httpHandler.ServeHTTP(cliRec, cliReq)

	if cliRec.Code != http.StatusOK {
		t.Fatalf("CLI login status = %d, want 200; body = %s", cliRec.Code, cliRec.Body.String())
	}

	var cliBody struct {
		SessionToken string `json:"sessionToken"`
	}
	if err := json.Unmarshal(cliRec.Body.Bytes(), &cliBody); err != nil {
		t.Fatalf("decode CLI login body: %v", err)
	}

	if cliBody.SessionToken == "" || len(cliRec.Result().Cookies()) != 0 {
		t.Errorf("CLI login token/cookies = %q/%d, want non-empty/0", cliBody.SessionToken, len(cliRec.Result().Cookies()))
	}
}

func TestHTTPServerLifecycle(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := NewHTTPServer(&conf.Server_HTTP{
		Addr:    "127.0.0.1:0",
		Timeout: durationpb.New(5 * time.Second),
	}, &service.Set{}, logger)

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, listener)
	}()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/api/admin/v1/accounts/me", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("request running server: %v", err)
	}

	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve() shutdown error = %v, want nil", err)
	}
}

func TestHTTPServerRunRejectsInvalidAddr(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := NewHTTPServer(&conf.Server_HTTP{
		Addr:    ":-1",
		Timeout: durationpb.New(5 * time.Second),
	}, &service.Set{}, logger)

	if err := srv.Run(t.Context()); err == nil {
		t.Fatal("Run(invalid addr) error = nil, want listen error")
	}
}
