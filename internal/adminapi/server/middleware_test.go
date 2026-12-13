package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

func TestRequestLogging(t *testing.T) {
	privateCause := errors.New("private database failure")
	for _, tt := range []struct {
		name      string
		level     slog.Level
		err       error
		wantLog   bool
		wantCause bool
	}{
		{name: "success at info", level: slog.LevelInfo},
		{name: "client failure at info", level: slog.LevelInfo, err: errno.InvalidArgument.WithCause(errors.New("private-input"))},
		{name: "success at debug", level: slog.LevelDebug, wantLog: true},
		{name: "client failure at debug", level: slog.LevelDebug, err: errno.InvalidArgument.WithCause(errors.New("private-input")), wantLog: true},
		{name: "server failure at info", level: slog.LevelInfo, err: errno.Fallback(privateCause), wantLog: true, wantCause: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.level}))
			calls := 0
			reply := &struct{}{}
			handler := requestLogging(logger)(func(_ context.Context, req any) (any, error) {
				calls++
				if req != "private-token" {
					t.Errorf("downstream request = %v, want original request", req)
				}

				return reply, tt.err
			})

			got, err := handler(t.Context(), "private-token")
			if calls != 1 || got != reply || err != tt.err {
				t.Errorf("requestLogging() calls/reply/error = %d/%v/%v, want 1/%v/%v", calls, got, err, reply, tt.err)
			}

			if logged := output.Len() > 0; logged != tt.wantLog {
				t.Fatalf("requestLogging(%s) output = %q, want log = %t", tt.name, output.String(), tt.wantLog)
			}

			if !tt.wantLog {
				return
			}

			var record map[string]any
			if err := json.Unmarshal(output.Bytes(), &record); err != nil {
				t.Fatalf("requestLogging(%s) output = %q, want one JSON record: %v", tt.name, output.String(), err)
			}

			if record["msg"] != "server request" || record["kind"] != "server" || record["latency"] == nil {
				t.Errorf("requestLogging(%s) record = %v, want fixed message, kind and latency", tt.name, record)
			}

			if strings.Contains(output.String(), "private-token") || strings.Contains(output.String(), "private-input") {
				t.Errorf("requestLogging(%s) leaked client data: %s", tt.name, output.String())
			}

			if hasCause := strings.Contains(output.String(), privateCause.Error()); hasCause != tt.wantCause {
				t.Errorf("requestLogging(%s) internal cause present = %t, want %t", tt.name, hasCause, tt.wantCause)
			}
		})
	}
}

func TestMiddlewareRecoversPanicWithoutLoggingRequest(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	chain := newMiddlewareChain(logger, func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next })
	handle := kratosmiddleware.Chain(chain...)(func(context.Context, any) (any, error) {
		panic(errors.New("private-panic-payload"))
	})

	_, err := handle(t.Context(), &adminv1.LoginRequest{Username: "admin", Password: "private-password"})
	if !errors.Is(err, errno.Internal) {
		t.Errorf("panic error = %v, want errno.Internal", err)
	}

	logs := output.String()
	if !strings.Contains(logs, `"panic_type":"*errors.errorString"`) ||
		!strings.Contains(logs, `"panic":"private-panic-payload"`) ||
		!strings.Contains(logs, `"stack":"goroutine`) || strings.Contains(logs, "private-password") {
		t.Errorf("panic logs = %s, want panic value, type, and stack without request payload", logs)
	}
}

func TestSanitizeErrors(t *testing.T) {
	rawErr := errors.New("mysql://user:secret@127.0.0.1/ingate")
	publicErr := errno.Gateway.NotFound.WithCause(errors.New("not found"))

	for _, tt := range []struct {
		name      string
		err       error
		wantErr   error
		wantCause error
	}{
		{name: "nil error"},
		{name: "public kratos error passes through", err: publicErr, wantErr: publicErr},
		{name: "raw error becomes internal fallback", err: rawErr, wantErr: errno.Internal, wantCause: rawErr},
		{name: "canceled context becomes request canceled", err: context.Canceled, wantErr: errno.RequestCanceled, wantCause: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := sanitizeErrors()(func(context.Context, any) (any, error) {
				return "ok", tt.err
			})

			reply, err := handler(t.Context(), nil)
			if tt.err == nil {
				if err != nil || reply != "ok" {
					t.Fatalf("sanitizeErrors(nil) = (%v, %v), want (ok, nil)", reply, err)
				}

				return
			}

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("sanitizeErrors(%v) = %v, want %v", tt.err, err, tt.wantErr)
			}

			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("sanitizeErrors(%v) lost internal cause %v", tt.err, tt.wantCause)
			}
		})
	}
}

func TestValidateRequests(t *testing.T) {
	called := false
	next := kratosmiddleware.Handler(func(context.Context, any) (any, error) {
		called = true

		return nil, nil
	})

	_, err := validateRequests()(next)(t.Context(), &adminv1.CreateGatewayRequest{Namespace: "team-a"})
	if code := kratoserrors.Code(err); code != 400 || called {
		t.Errorf("validateRequests(empty) = code %d / called %t, want 400 / false", code, called)
	}

	valid := &adminv1.CreateGatewayRequest{
		Namespace:   "team-a",
		DisplayName: "Public Gateway",
		Listeners: []*adminv1.Listener{{
			Name:     "http",
			Protocol: adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTP,
			Port:     8080,
		}},
	}
	if _, err := validateRequests()(next)(t.Context(), valid); err != nil || !called {
		t.Errorf("validateRequests(valid) = err %v / called %t, want nil / true", err, called)
	}
}

func TestRequireSession(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	digest := sha256.Sum256([]byte(token))
	id := hex.EncodeToString(digest[:])

	for _, tt := range []struct {
		name           string
		header         string
		createSession  bool
		accountVersion uint64
		redisFailure   bool
		expired        bool
		wantStatus     int
	}{
		{name: "valid", header: "Bearer " + token, createSession: true, accountVersion: 7, wantStatus: http.StatusOK},
		{name: "missing bearer", wantStatus: http.StatusUnauthorized},
		{name: "malformed token", header: "Bearer invalid", wantStatus: http.StatusUnauthorized},
		{name: "unknown token", header: "Bearer " + token, wantStatus: http.StatusUnauthorized},
		{name: "revoked session", header: "Bearer " + token, createSession: true, accountVersion: 8, wantStatus: http.StatusUnauthorized},
		{name: "expired session", header: "Bearer " + token, createSession: true, expired: true, wantStatus: http.StatusUnauthorized},
		{name: "Redis unavailable", header: "Bearer " + token, redisFailure: true, wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				mock.ExpectClose()
				if err := db.Close(); err != nil {
					t.Error(err)
				}

				if err := mock.ExpectationsWereMet(); err != nil {
					t.Error(err)
				}
			})

			gormDB, err := gorm.Open(gormmysql.New(gormmysql.Config{
				Conn:                      db,
				SkipInitializeWithVersion: true,
			}), &gorm.Config{DisableAutomaticPing: true})
			if err != nil {
				t.Fatal(err)
			}

			redisServer := miniredis.RunT(t)
			client := goredis.NewClient(&goredis.Options{Addr: redisServer.Addr()})
			t.Cleanup(func() { _ = client.Close() })

			sessions := store.NewSessions(client)
			if tt.createSession {
				if err := sessions.Create(t.Context(), id, types.Session{
					AccountID:      1,
					AccountVersion: 7,
				}, time.Now().Add(time.Hour)); err != nil {
					t.Fatal(err)
				}

				if tt.expired {
					redisServer.FastForward(2 * time.Hour)
				} else {
					expectSessionVersionLoad(mock, tt.accountVersion)
				}
			}

			if tt.redisFailure {
				redisServer.SetError("test Redis failure")
			}

			accounts := service.NewAccount(store.NewAccounts(gormDB, sessions), sessions)
			httpServer := kratoshttp.NewServer(kratoshttp.Middleware(requireSession(accounts)))
			calls := 0
			httpServer.Route("/").GET("/session", func(ctx kratoshttp.Context) error {
				handler := ctx.Middleware(func(ctx context.Context, _ any) (any, error) {
					calls++
					identity, ok := service.SessionFromContext(ctx)
					if !ok || identity.ID != id || identity.AccountID != 1 {
						t.Errorf("identity = %+v, present = %t", identity, ok)
					}

					return nil, nil
				})
				if _, err := handler(ctx, nil); err != nil {
					return err
				}

				return ctx.Result(http.StatusOK, map[string]string{"status": "ok"})
			})

			request := httptest.NewRequest(http.MethodGet, "/session", nil)
			request.Header.Set("Authorization", tt.header)
			response := httptest.NewRecorder()
			httpServer.ServeHTTP(response, request)
			if response.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d; body = %s", response.Code, tt.wantStatus, response.Body.String())
			}

			wantCalls := 0
			if tt.wantStatus == http.StatusOK {
				wantCalls = 1
			}

			if calls != wantCalls {
				t.Errorf("downstream calls = %d, want %d", calls, wantCalls)
			}

			if tt.name == "valid" {
				checkSessionVersionRevocation(t, mock, accounts, token)
			}
		})
	}
}

func TestBearerToken(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		wantToken     string
		wantOK        bool
	}{
		{name: "standard", authorization: "Bearer abc", wantToken: "abc", wantOK: true},
		{name: "case insensitive", authorization: "bearer abc", wantToken: "abc", wantOK: true},
		{name: "missing", authorization: "Bearer", wantOK: false},
		{name: "wrong scheme", authorization: "Basic abc", wantOK: false},
		{name: "extra field", authorization: "Bearer abc def", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token, ok := bearerToken(tt.authorization)
			if token != tt.wantToken || ok != tt.wantOK {
				t.Errorf("bearerToken(%q) = (%q, %t), want (%q, %t)", tt.authorization, token, ok, tt.wantToken, tt.wantOK)
			}
		})
	}
}

func checkSessionVersionRevocation(t *testing.T, mock sqlmock.Sqlmock, accounts *service.Account, token string) {
	t.Helper()

	// 命中缓存时不应再访问 MySQL。
	if _, err := accounts.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("Authenticate(cached session version) error = %v, want nil without SQL", err)
	}

	oldHash, err := bcrypt.GenerateFromPassword([]byte("current-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("generate test password hash: %v", err)
	}

	mock.ExpectQuery("SELECT .* FROM `accounts`").WithArgs(uint64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "password_hash", "session_version"}).AddRow(1, string(oldHash), 7))
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE `accounts` SET .*session_version").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := accounts.ChangePassword(t.Context(), 1, "current-password", "new-password"); err != nil {
		t.Fatalf("ChangePassword() error = %v, want nil", err)
	}

	expectSessionVersionLoad(mock, 8)
	if _, err := accounts.Authenticate(t.Context(), token); !errors.Is(err, service.ErrSessionRequired) {
		t.Errorf("Authenticate(old token after password change) error = %v, want ErrSessionRequired", err)
	}
}

func expectSessionVersionLoad(mock sqlmock.Sqlmock, version uint64) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `session_version` FROM `accounts` .*FOR UPDATE").WithArgs(uint64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"session_version"}).AddRow(version))
	mock.ExpectCommit()
}
