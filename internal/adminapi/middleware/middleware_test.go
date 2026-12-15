package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/pashagolub/pgxmock/v5"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestRequireNamespaceRejectsInvalidNamespace(t *testing.T) {
	router := gin.New()
	router.GET("/namespaces/:namespace/gateways", RequireNamespace(), func(c *gin.Context) {
		if got := service.NamespaceFromContext(c.Request.Context()); got != "team-a" {
			t.Errorf("NamespaceFromContext() = %q, want team-a", got)
		}

		c.Status(http.StatusOK)
	})

	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/namespaces/INVALID_NS/gateways", nil))
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), errorsx.ErrInvalidArgument.Reason) {
		t.Errorf("invalid namespace = %d %s, want 400 INVALID_ARGUMENT", badRec.Code, badRec.Body.String())
	}

	goodRec := httptest.NewRecorder()
	router.ServeHTTP(goodRec, httptest.NewRequest(http.MethodGet, "/namespaces/team-a/gateways", nil))
	if goodRec.Code != http.StatusOK {
		t.Errorf("valid namespace = %d, want 200", goodRec.Code)
	}
}

func TestRequireSession(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	digest := sha256.Sum256([]byte(token))
	id := hex.EncodeToString(digest[:])

	for _, tt := range []struct {
		name           string
		header         string
		cookie         string
		createSession  bool
		accountVersion uint64
		redisFailure   bool
		expired        bool
		wantStatus     int
	}{
		{name: "valid bearer", header: "Bearer " + token, createSession: true, accountVersion: 7, wantStatus: http.StatusOK},
		{name: "valid cookie", cookie: "ingate_session=" + token, createSession: true, accountVersion: 7, wantStatus: http.StatusOK},
		{name: "missing credential", wantStatus: http.StatusUnauthorized},
		{name: "malformed token", header: "Bearer invalid", wantStatus: http.StatusUnauthorized},
		{name: "mixed bearer and cookie", header: "Bearer " + token, cookie: "ingate_session=" + token, wantStatus: http.StatusUnauthorized},
		{name: "duplicate cookie", cookie: "ingate_session=" + token + "; ingate_session=" + token, wantStatus: http.StatusUnauthorized},
		{name: "unknown token", header: "Bearer " + token, wantStatus: http.StatusUnauthorized},
		{name: "revoked session", header: "Bearer " + token, createSession: true, accountVersion: 8, wantStatus: http.StatusUnauthorized},
		{name: "expired session", header: "Bearer " + token, createSession: true, expired: true, wantStatus: http.StatusUnauthorized},
		{name: "Redis unavailable", header: "Bearer " + token, redisFailure: true, wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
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

			accounts := service.NewAccount(store.NewAccounts(mock, sessions), sessions)
			router := gin.New()
			calls := 0
			router.GET("/session", RequireSession(accounts), func(c *gin.Context) {
				calls++
				identity, ok := service.SessionFromContext(c.Request.Context())
				if !ok || identity.ID != id || identity.AccountID != 1 {
					t.Errorf("identity = %+v, present = %t", identity, ok)
				}

				c.JSON(http.StatusOK, gin.H{})
			})

			request := httptest.NewRequest(http.MethodGet, "/session", nil)
			if tt.header != "" {
				request.Header.Set("Authorization", tt.header)
			}

			if tt.cookie != "" {
				request.Header.Set("Cookie", tt.cookie)
			}

			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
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

			if tt.name == "valid bearer" {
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

func checkSessionVersionRevocation(t *testing.T, mock pgxmock.PgxPoolIface, accounts *service.Account, token string) {
	t.Helper()

	if _, err := accounts.Authenticate(t.Context(), token); err != nil {
		t.Fatalf("Authenticate(cached session version) error = %v, want nil without SQL", err)
	}

	oldHash, err := bcrypt.GenerateFromPassword([]byte("current-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("generate test password hash: %v", err)
	}

	now := time.Now().UTC()
	mock.ExpectQuery("SELECT id, username, password_hash, session_version, created_at, updated_at FROM accounts").
		WithArgs(int64(1)).
		WillReturnRows(pgxmock.NewRows([]string{"id", "username", "password_hash", "session_version", "created_at", "updated_at"}).
			AddRow(int64(1), "admin", string(oldHash), int64(7), now, now))
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE accounts").
		WithArgs(pgxmock.AnyArg(), int64(1), string(oldHash)).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))
	mock.ExpectCommit()

	if err := accounts.ChangePassword(t.Context(), 1, "current-password", "new-password"); err != nil {
		t.Fatalf("ChangePassword() error = %v, want nil", err)
	}

	expectSessionVersionLoad(mock, 8)
	if _, err := accounts.Authenticate(t.Context(), token); !errors.Is(err, errno.ErrAuthSessionRequired) {
		t.Errorf("Authenticate(old token after password change) error = %v, want ErrAuthSessionRequired", err)
	}
}

func expectSessionVersionLoad(mock pgxmock.PgxPoolIface, version uint64) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT session_version FROM accounts").
		WithArgs(int64(1)).
		WillReturnRows(pgxmock.NewRows([]string{"session_version"}).AddRow(int64(version)))
	mock.ExpectCommit()
}
