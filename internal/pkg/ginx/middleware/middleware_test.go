package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestLogger(t *testing.T) {
	privateCause := errors.New("private database failure")
	for _, tt := range []struct {
		name      string
		level     slog.Level
		err       error
		wantLog   bool
		wantCause bool
	}{
		{name: "success at info", level: slog.LevelInfo},
		{name: "client failure at info", level: slog.LevelInfo, err: errorsx.ErrInvalidArgument.WithCause(errors.New("private-input"))},
		{name: "success at debug", level: slog.LevelDebug, wantLog: true},
		{name: "client failure at debug", level: slog.LevelDebug, err: errorsx.ErrInvalidArgument.WithCause(errors.New("private-input")), wantLog: true},
		{name: "server failure at info", level: slog.LevelInfo, err: errorsx.ErrInternal.WithCause(privateCause), wantLog: true, wantCause: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.level}))

			router := gin.New()
			router.Use(Logger(logger))
			router.POST("/test", func(c *gin.Context) {
				core.WriteResponse(c, gin.H{}, tt.err)
			})

			req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"password":"private-token"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if logged := output.Len() > 0; logged != tt.wantLog {
				t.Fatalf("Logger(%s) output = %q, want log = %t", tt.name, output.String(), tt.wantLog)
			}

			if rec.Header().Get("X-Request-Id") == "" {
				t.Errorf("Logger(%s) did not set X-Request-Id response header", tt.name)
			}

			if !tt.wantLog {
				return
			}

			var record map[string]any
			if err := json.Unmarshal(output.Bytes(), &record); err != nil {
				t.Fatalf("Logger(%s) output = %q, want JSON: %v", tt.name, output.String(), err)
			}

			requestObj, _ := record["request"].(map[string]any)
			responseObj, _ := record["response"].(map[string]any)
			if requestObj["route"] != "/test" || responseObj["latency"] == nil {
				t.Errorf("Logger(%s) record = %v, want request.route and response.latency", tt.name, record)
			}

			if strings.Contains(output.String(), "private-token") || strings.Contains(output.String(), "private-input") {
				t.Errorf("Logger(%s) leaked client data: %s", tt.name, output.String())
			}

			if hasCause := strings.Contains(output.String(), privateCause.Error()); hasCause != tt.wantCause {
				t.Errorf("Logger(%s) internal cause present = %t, want %t", tt.name, hasCause, tt.wantCause)
			}
		})
	}
}

func TestRecoveryTimeoutMaxBodyAndRequireJSON(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))

	type payload struct {
		Name string `json:"name"`
	}

	router := gin.New()
	router.Use(Logger(logger), Recovery(logger), Timeout(50*time.Millisecond), MaxBodySize(DefaultMaxBodyBytes), RequireJSON())
	router.POST("/panic", func(c *gin.Context) {
		panic(errors.New("private-panic-payload"))
	})
	router.POST("/items", func(c *gin.Context) {
		core.HandleJSONRequest(c, func(_ context.Context, req *payload) (any, error) {
			return req, nil
		})
	})
	router.GET("/deadline", func(c *gin.Context) {
		if _, ok := c.Request.Context().Deadline(); !ok {
			t.Error("Timeout() did not attach deadline")
		}

		core.WriteResponse(c, nil, nil)
	})

	panicReq := httptest.NewRequest(http.MethodPost, "/panic", strings.NewReader(`{"password":"private-password"}`))
	panicReq.Header.Set("Content-Type", "application/json")
	panicRec := httptest.NewRecorder()
	router.ServeHTTP(panicRec, panicReq)

	if panicRec.Code != http.StatusInternalServerError || !strings.Contains(panicRec.Body.String(), errorsx.ErrInternal.Reason) {
		t.Errorf("panic response = %d %s, want 500 INTERNAL_SERVER_ERROR", panicRec.Code, panicRec.Body.String())
	}

	logs := output.String()
	if !strings.Contains(logs, `"panic_type":"*errors.errorString"`) ||
		!strings.Contains(logs, `"panic":"private-panic-payload"`) ||
		!strings.Contains(logs, `"stack":"goroutine`) || strings.Contains(logs, "private-password") {
		t.Errorf("panic logs = %s, want panic details without request payload", logs)
	}

	plainReq := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"ok"}`))
	plainReq.Header.Set("Content-Type", "text/plain")
	plainRec := httptest.NewRecorder()
	router.ServeHTTP(plainRec, plainReq)
	if plainRec.Code != http.StatusBadRequest {
		t.Errorf("non-JSON content-type = %d, want 400", plainRec.Code)
	}

	bigReq := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"`+strings.Repeat("x", int(DefaultMaxBodyBytes))+`"}`))
	bigReq.Header.Set("Content-Type", "application/json")
	bigRec := httptest.NewRecorder()
	router.ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body = %d, want 413", bigRec.Code)
	}

	deadlineRec := httptest.NewRecorder()
	router.ServeHTTP(deadlineRec, httptest.NewRequest(http.MethodGet, "/deadline", nil))
	if deadlineRec.Code != http.StatusOK {
		t.Errorf("deadline status = %d, want 200", deadlineRec.Code)
	}
}
