package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type jsonReq struct {
	Name string `json:"name" binding:"required"`
}

type queryReq struct {
	PageSize int32 `form:"pageSize" binding:"min=0,max=100"`
}

type uriReq struct {
	ID string `uri:"id" binding:"required"`
}

type crossFieldReq struct {
	A bool `json:"a"`
	B bool `json:"b"`
}

func (r *crossFieldReq) Validate() error {
	if r.A && r.B {
		return errors.New("a and b are mutually exclusive")
	}

	return nil
}

func TestHandleJSONRequest(t *testing.T) {
	router := gin.New()
	router.POST("/items", func(c *gin.Context) {
		HandleJSONRequest(c, func(_ context.Context, req *jsonReq) (any, error) {
			return gin.H{"name": req.Name}, nil
		})
	})

	t.Run("valid JSON succeeds", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"demo"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"demo"`) {
			t.Errorf("response = %d %s, want 200 demo", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid JSON syntax returns 400 INVALID_ARGUMENT", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{invalid`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errorsx.ErrInvalidArgument.Reason) {
			t.Errorf("response = %d %s, want 400 INVALID_ARGUMENT", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing required field returns 400 INVALID_ARGUMENT", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("response = %d %s, want 400", rec.Code, rec.Body.String())
		}
	})
}

func TestHandleQueryUriAndEmptyRequests(t *testing.T) {
	router := gin.New()
	router.GET("/items", func(c *gin.Context) {
		HandleQueryRequest(c, func(_ context.Context, req *queryReq) (any, error) {
			return gin.H{"pageSize": req.PageSize}, nil
		})
	})
	router.GET("/items/:id", func(c *gin.Context) {
		HandleUriRequest(c, func(_ context.Context, req *uriReq) (any, error) {
			return gin.H{"id": req.ID}, nil
		})
	})
	router.POST("/noop", func(c *gin.Context) {
		HandleEmptyJSONRequest(c, func(_ context.Context) (any, error) {
			return nil, nil
		})
	})

	qRec := httptest.NewRecorder()
	router.ServeHTTP(qRec, httptest.NewRequest(http.MethodGet, "/items?pageSize=200", nil))
	if qRec.Code != http.StatusBadRequest {
		t.Errorf("out-of-range query = %d, want 400", qRec.Code)
	}

	uRec := httptest.NewRecorder()
	router.ServeHTTP(uRec, httptest.NewRequest(http.MethodGet, "/items/abc", nil))
	if uRec.Code != http.StatusOK || !strings.Contains(uRec.Body.String(), `"id":"abc"`) {
		t.Errorf("uri request = %d %s, want 200 abc", uRec.Code, uRec.Body.String())
	}

	emptyRec := httptest.NewRecorder()
	router.ServeHTTP(emptyRec, httptest.NewRequest(http.MethodPost, "/noop", nil))
	if emptyRec.Code != http.StatusOK || strings.TrimSpace(emptyRec.Body.String()) != "{}" {
		t.Errorf("empty POST = %d %q, want 200 {}", emptyRec.Code, emptyRec.Body.String())
	}

	badEmptyRec := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPost, "/noop", strings.NewReader(`{bad-json`))
	badReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(badEmptyRec, badReq)
	if badEmptyRec.Code != http.StatusBadRequest {
		t.Errorf("empty POST with malformed JSON = %d, want 400", badEmptyRec.Code)
	}
}

func TestWriteResponseSanitizesUnmappedErrors(t *testing.T) {
	const rawSecret = "postgres://ingate:super-secret@127.0.0.1/ingate"

	router := gin.New()
	router.GET("/fail", func(c *gin.Context) {
		WriteResponse(c, nil, errors.New(rawSecret))
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/fail", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body = %s", rec.Code, rec.Body.String())
	}

	if strings.Contains(rec.Body.String(), rawSecret) {
		t.Errorf("response leaked raw internal error: %s", rec.Body.String())
	}
}

func TestHandleRequestRunsValidator(t *testing.T) {
	router := gin.New()
	router.POST("/check", func(c *gin.Context) {
		HandleJSONRequest(c, func(_ context.Context, req *crossFieldReq) (*crossFieldReq, error) {
			return req, nil
		})
	})

	badReq := httptest.NewRequest(http.MethodPost, "/check", strings.NewReader(`{"a":true,"b":true}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), errorsx.ErrInvalidArgument.Reason) {
		t.Errorf("invalid cross-field req = %d %s, want 400 INVALID_ARGUMENT", badRec.Code, badRec.Body.String())
	}

	okReq := httptest.NewRequest(http.MethodPost, "/check", strings.NewReader(`{"a":true,"b":false}`))
	okReq.Header.Set("Content-Type", "application/json")
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Errorf("valid cross-field req = %d %s, want 200", okRec.Code, okRec.Body.String())
	}
}
