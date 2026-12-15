package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-cmp/cmp"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
	ginxmw "github.com/lgc202/ingate/internal/pkg/ginx/middleware"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestGatewaySpecJSONBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(ginxmw.MaxBodySize(ginxmw.DefaultMaxBodyBytes), ginxmw.RequireJSON())
	router.POST("/gateways", func(c *gin.Context) {
		core.HandleJSONRequest(c, func(_ context.Context, req *api.CreateGatewayRequest) (*api.CreateGatewayRequest, error) {
			return req, nil
		})
	})
	router.PUT("/gateways/:name", func(c *gin.Context) {
		core.HandleJSONRequest(c, func(_ context.Context, req *api.UpdateGatewayRequest) (*api.UpdateGatewayRequest, error) {
			return req, nil
		})
	})

	t.Run("malformed JSON returns 400 INVALID_ARGUMENT", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodPost,
			"/gateways",
			strings.NewReader(`{"displayName":`),
		)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errorsx.ErrInvalidArgument.Reason) {
			t.Errorf("malformed JSON = %d %s, want 400 INVALID_ARGUMENT", rec.Code, rec.Body.String())
		}
	})

	t.Run("oversized body returns 413 PAYLOAD_TOO_LARGE", func(t *testing.T) {
		body := `{"displayName":"` + strings.Repeat("x", int(ginxmw.DefaultMaxBodyBytes)) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/gateways", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), errorsx.ErrPayloadTooLarge.Reason) {
			t.Errorf("oversized body = %d %s, want 413 PAYLOAD_TOO_LARGE", rec.Code, rec.Body.String())
		}
	})

	t.Run("update requires version", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodPut,
			"/gateways/edge",
			strings.NewReader(`{"displayName":"gw","listeners":[{"name":"http","protocol":"HTTP","port":8080}]}`),
		)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errorsx.ErrInvalidArgument.Reason) {
			t.Errorf("missing version = %d %s, want 400 INVALID_ARGUMENT", rec.Code, rec.Body.String())
		}
	})

	t.Run("valid gateway spec round-trips directly", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodPost,
			"/gateways",
			strings.NewReader(`{"displayName":"gw","listeners":[{"name":"http","protocol":"HTTP","port":8080}]}`),
		)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"protocol":"HTTP"`) {
			t.Errorf("valid gateway = %d %s, want 200 with HTTP protocol", rec.Code, rec.Body.String())
		}
	})
}

func TestToBackendOrdersEndpointsWithoutMutatingInput(t *testing.T) {
	endpoints := []gatewayv1alpha1.Endpoint{
		{Address: "b.example.com", Port: 8080, Weight: 3},
		{Address: "a.example.com", Port: 9090, Weight: 2},
		{Address: "a.example.com", Port: 8080, Weight: 1},
	}
	backend := types.Resource[gatewayv1alpha1.BackendSpec]{
		Spec: gatewayv1alpha1.BackendSpec{Endpoints: slices.Clone(endpoints)},
	}

	response := toBackend(backend)
	want := []gatewayv1alpha1.Endpoint{
		{Address: "a.example.com", Port: 8080, Weight: 1},
		{Address: "a.example.com", Port: 9090, Weight: 2},
		{Address: "b.example.com", Port: 8080, Weight: 3},
	}
	if diff := cmp.Diff(want, response.Endpoints); diff != "" {
		t.Errorf("toBackend() endpoints mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(endpoints, backend.Spec.Endpoints); diff != "" {
		t.Errorf("toBackend() modified input (-want +got):\n%s", diff)
	}
}

func TestToMCPBackendDefaultsPath(t *testing.T) {
	got := toMCPBackend(service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{
		Resource: types.Resource[gatewayv1alpha1.MCPBackendSpec]{
			Name:      "tools",
			Namespace: "default",
		},
	})
	if got.Path == nil || *got.Path != "/mcp" {
		t.Errorf("toMCPBackend() path = %v, want /mcp", got.Path)
	}
}

func TestToAccessLogJSONSerializesUint64AsStrings(t *testing.T) {
	record := accesslog.Record{
		Entry: accesslog.Entry{
			StartTime:      time.Unix(1800000000, 0).UTC(),
			DurationMS:     42,
			StatusCode:     200,
			RateLimitRule:  "burst-rps",
			ResponseDetail: "",
		},
		Model: &accesslog.Model{
			RouteName:      "dev/models",
			BackendName:    "dev/deepseek",
			RequestedModel: "coding-best",
			UpstreamModel:  "deepseek-reasoner",
			InputTokens:    ptr.To(uint64(120)),
			Fallback:       true,
			AttemptCount:   2,
		},
	}

	raw, err := json.Marshal(toAccessLog(record))
	if err != nil {
		t.Fatalf("json.Marshal(toAccessLog) error = %v", err)
	}

	body := string(raw)
	if !strings.Contains(body, `"durationMs":"42"`) || !strings.Contains(body, `"inputTokens":"120"`) ||
		!strings.Contains(body, `"fallback":true`) || !strings.Contains(body, `"attemptCount":2`) {
		t.Errorf("access log JSON = %s, want stringified uint64 and fallback metadata", body)
	}
}

func TestUsageQueryGroupByBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/model-usage", func(c *gin.Context) {
		core.HandleQueryRequest(c, func(_ context.Context, req *api.ModelUsageRequest) (*api.ModelUsageRequest, error) {
			return req, nil
		})
	})
	router.GET("/mcp-usage", func(c *gin.Context) {
		core.HandleQueryRequest(c, func(_ context.Context, req *api.MCPUsageRequest) (*api.MCPUsageRequest, error) {
			return req, nil
		})
	})

	window := "startTime=2026-12-15T00:00:00Z&endTime=2026-12-15T01:00:00Z"
	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "model requested_model", path: "/model-usage?" + window + "&groupBy=requested_model", wantStatus: http.StatusOK},
		{name: "model upstream_model", path: "/model-usage?" + window + "&groupBy=upstream_model", wantStatus: http.StatusOK},
		{name: "model consumer_name", path: "/model-usage?" + window + "&groupBy=consumer_name", wantStatus: http.StatusOK},
		{name: "model invalid", path: "/model-usage?" + window + "&groupBy=model", wantStatus: http.StatusBadRequest},
		{name: "mcp mcp_name", path: "/mcp-usage?" + window + "&groupBy=mcp_name", wantStatus: http.StatusOK},
		{name: "mcp mcp_method", path: "/mcp-usage?" + window + "&groupBy=mcp_method", wantStatus: http.StatusOK},
		{name: "mcp consumer_name", path: "/mcp-usage?" + window + "&groupBy=consumer_name", wantStatus: http.StatusOK},
		{name: "mcp invalid", path: "/mcp-usage?" + window + "&groupBy=tool", wantStatus: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Errorf("GET %s = %d %s, want %d", tt.path, rec.Code, rec.Body.String(), tt.wantStatus)
			}
		})
	}
}
