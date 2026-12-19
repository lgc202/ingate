package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCSRF(t *testing.T) {
	for _, tt := range []struct {
		name   string
		origin string
		header string
		cookie string
		fetch  string
		bearer string
		status int
	}{
		{name: "same origin", origin: "http://127.0.0.1:5173", header: "1", cookie: "ingate_session=opaque", status: 204},
		{name: "cross origin", origin: "https://attacker.example", header: "1", cookie: "ingate_session=opaque", status: 403},
		{name: "no origin", header: "1", status: 403},
		{name: "no custom header", origin: "http://127.0.0.1:5173", cookie: "ingate_session=opaque", status: 403},
		{name: "duplicate cookie", origin: "http://127.0.0.1:5173", header: "1", cookie: "ingate_session=a; ingate_session=b", status: 403},
		{name: "cross site metadata", origin: "http://127.0.0.1:5173", header: "1", cookie: "ingate_session=opaque", fetch: "cross-site", status: 403},
		{name: "mixed credentials", origin: "http://127.0.0.1:5173", header: "1", cookie: "ingate_session=opaque", bearer: "Bearer other", status: 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			router := gin.New()
			router.Use(CSRF())
			router.POST("/api/admin/v1/auth/login", func(c *gin.Context) {
				called = true
				c.Status(http.StatusNoContent)
			})

			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/admin/v1/auth/login", nil)
			req.Header.Set("Origin", tt.origin)
			req.Header.Set(BrowserHeader, tt.header)
			req.Header.Set("Cookie", tt.cookie)
			req.Header.Set("Sec-Fetch-Site", tt.fetch)
			req.Header.Set("Authorization", tt.bearer)

			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)

			if response.Code != tt.status || called != (tt.status == 204) {
				t.Errorf("CSRF(%s) status/called = %d/%t, want %d/%t", tt.name, response.Code, called, tt.status, tt.status == 204)
			}
		})
	}
}

func TestCSRFSameBrowserOrigin(t *testing.T) {
	for _, tt := range []struct {
		origin string
		want   bool
	}{
		{origin: "https://console.example", want: true},
		{origin: "http://console.example", want: false},
		{origin: "null", want: false},
		{origin: "https://console.example/", want: false},
		{origin: "https://console.example.attacker.example", want: false},
	} {
		req := httptest.NewRequest(http.MethodPost, "https://console.example/api/admin/v1/auth/login", nil)
		req.Header.Set("Origin", tt.origin)

		if got := sameBrowserOrigin(req); got != tt.want {
			t.Errorf("sameBrowserOrigin(%q) = %t, want %t", tt.origin, got, tt.want)
		}
	}
}

func TestCSRFSkipsBearerClients(t *testing.T) {
	router := gin.New()
	router.Use(CSRF())
	router.GET("/api/admin/v1/accounts/me", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer cli-token" {
			t.Error("CSRF() modified Bearer Authorization header")
		}

		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8000/api/admin/v1/accounts/me", nil)
	req.Header.Set("Authorization", "Bearer cli-token")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)

	if response.Code != http.StatusNoContent {
		t.Errorf("CSRF(Bearer) status = %d, want 204", response.Code)
	}
}
