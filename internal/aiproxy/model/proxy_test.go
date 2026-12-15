package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/httpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/aiproxy/xds/xdstest"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

const testEntryHost = "gateway/team-a/public/listener/api"

type roundTripFunc func(*http.Request) (*http.Response, error)

type failingBody struct {
	err   error
	reads int
}

type trackingBody struct {
	reader io.Reader
	closes int
	onEOF  func()
}

type entryBody struct {
	*strings.Reader
	read bool
}

type logTransport struct {
	forwardError error
	streamError  error
	contentType  string
	body         string
}

type delayedReadError struct {
	err error
}

type fakeAccessLogReporter struct {
	event   *alsv1.ModelLog
	missing int
}

type fakeRateLimitService struct {
	calls       []*policyv1.CheckLimitsRequest
	recordCalls []*policyv1.RecordTokensRequest
	reply       *policyv1.CheckLimitsReply
	err         error
}

func (f *fakeRateLimitService) CheckLimits(_ context.Context, req *policyv1.CheckLimitsRequest, _ ...grpc.CallOption) (*policyv1.CheckLimitsReply, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}

	return f.reply, nil
}

func (f *fakeRateLimitService) RecordTokens(_ context.Context, req *policyv1.RecordTokensRequest, _ ...grpc.CallOption) (*policyv1.RecordTokensReply, error) {
	f.recordCalls = append(f.recordCalls, req)

	return &policyv1.RecordTokensReply{}, nil
}

type modelLogRecord struct {
	Level        string          `json:"level"`
	Message      string          `json:"msg"`
	Operation    string          `json:"operation"`
	ListenerPort int             `json:"listener_port"`
	Entry        string          `json:"entry"`
	Route        string          `json:"route"`
	Consumer     string          `json:"consumer"`
	Code         int             `json:"code"`
	Reason       string          `json:"reason"`
	Interrupted  bool            `json:"interrupted"`
	Latency      float64         `json:"latency"`
	InputTokens  json.RawMessage `json:"input_tokens"`
	OutputTokens json.RawMessage `json:"output_tokens"`
}

func TestProxyChatCompletionIsolatesHeadersAndRewritesModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		called := false
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			called = true
			var fields map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
				t.Errorf("Decode(outbound body) error = %v", err)
			}

			if string(fields["model"]) != `"code-v2"` {
				t.Errorf("outbound model = %s, want code-v2", fields["model"])
			}

			if r.Header.Get(aidataplane.TargetHeader) == "spoofed" || r.Header.Get(aidataplane.TargetHeader) == "" {
				t.Errorf("target = %q, want generated target", r.Header.Get(aidataplane.TargetHeader))
			}

			for _, name := range []string{
				"Authorization", "Cookie", "X-Api-Key", "X-Custom-Secret", "Forwarded", "X-Forwarded-For",
				"X-Envoy-Upstream-Rq-Timeout-Ms", "X-Ai-Eg-Model", "Content-Length", "Trailer",
			} {
				if r.Header.Get(name) != "" {
					t.Errorf("retained client header %q", name)
				}
			}

			if r.URL.Host != "ingate-ai-egress" || r.URL.RawQuery != "" || r.GetBody == nil || len(r.TransferEncoding) != 0 || len(r.Trailer) != 0 {
				t.Errorf("outbound request = %s, want fixed fresh request without framing inheritance", r.URL)
			}

			if r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("User-Agent") != "" {
				t.Errorf("Accept/User-Agent = %q/%q, want allowed negotiation and no client identity", r.Header.Get("Accept"), r.Header.Get("User-Agent"))
			}

			return upstreamResponse(http.StatusAccepted, `{"accepted":true}`, nil), nil
		})
		proxy, _ := newTestProxy(t, transport, 1024, nil, fixtureConfig(t))
		request := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		request.URL.Host = "untrusted.example"
		request.URL.RawQuery = "key=secret"
		request.Header.Set("Authorization", "private credential")
		request.Header.Set("Cookie", "private cookie")
		request.Header.Set("X-Api-Key", "private key")
		request.Header.Set("X-Custom-Secret", "private value")
		request.Header.Set("Forwarded", "for=untrusted")
		request.Header.Set("X-Forwarded-For", "untrusted")
		request.Header.Set("X-Envoy-Upstream-Rq-Timeout-Ms", "1")
		request.Header.Set("X-Ai-Eg-Model", "spoofed")
		request.Header.Set(aidataplane.TargetHeader, "spoofed")
		request.Header.Set("Accept", "text/event-stream")
		request.Header.Set("User-Agent", "private client identity")
		request.Header.Set("Content-Length", "999")
		request.Header.Set("Trailer", "Digest")
		request.Trailer = http.Header{"Digest": {"original"}}
		request.TransferEncoding = []string{"chunked"}
		request.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("original")), nil }
		response := httptest.NewRecorder()

		proxy.ServeHTTP(response, request)

		if !called || response.Code != http.StatusAccepted || response.Body.String() != `{"accepted":true}` {
			t.Errorf("ChatCompletion() = (called %t, status %d, body %s), want original upstream response", called, response.Code, response.Body)
		}

		if request.URL.Host != "untrusted.example" || request.Header.Get("Content-Length") != "999" || request.GetBody == nil || len(request.Trailer) != 1 {
			t.Error("ChatCompletion() modified the original request metadata")
		}
	})
}

func TestProxyRejectsInvalidEntryBeforeBodyRead(t *testing.T) {
	proxy := New(Options{
		XDS:          xds.NewClient(nil, "test", slog.New(slog.DiscardHandler)),
		Client:       &http.Client{},
		MaxBodyBytes: 1024,
		Logger:       slog.New(slog.DiscardHandler),
	})
	for _, tt := range []struct {
		name  string
		ports []string
		hosts []string
	}{
		{name: "missing port", hosts: []string{testEntryHost}},
		{name: "missing host", ports: []string{"8080"}},
		{name: "combined port", ports: []string{"8080,9090"}, hosts: []string{"host"}},
		{name: "empty host", ports: []string{"8080"}, hosts: []string{""}},
		{name: "zero port", ports: []string{"0"}, hosts: []string{"host"}},
		{name: "overflow port", ports: []string{"65536"}, hosts: []string{"host"}},
		{name: "invalid port", ports: []string{"http"}, hosts: []string{"host"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := &entryBody{Reader: strings.NewReader(`{"model":"coding"}`)}
			request := httptest.NewRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, body)
			for _, port := range tt.ports {
				request.Header.Add(aidataplane.ListenerPortHeader, port)
			}

			for _, host := range tt.hosts {
				request.Header.Add(aidataplane.HostNameHeader, host)
			}

			response := httptest.NewRecorder()
			proxy.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest || body.read {
				t.Errorf("invalid entry(%s) status/bodyRead = %d/%t, want 400/false", tt.name, response.Code, body.read)
			}

			want := map[string]any{"error": map[string]any{
				"message": "invalid model entry", "type": "invalid_request_error", "param": nil, "code": "INVALID_MODEL_ENTRY",
			}}
			if diff := cmp.Diff(want, decodeJSONBody(t, response)); diff != "" {
				t.Errorf("invalid entry(%s) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestProxyRejectsBeforeClientCallAndEnforcesLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return upstreamResponse(http.StatusNoContent, "", nil), nil
		})
		body := `{"model":"coding"}`
		proxy, _ := newTestProxy(t, transport, int64(len(body)), nil, fixtureConfig(t))

		// 正好达到字节上限应放行。
		response := httptest.NewRecorder()
		proxy.ServeHTTP(response, newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, body))
		if response.Code != http.StatusNoContent || calls != 1 {
			t.Fatalf("exact limit = (%d, calls %d), want 204/1", response.Code, calls)
		}

		// 超过上限、未知模型、跨入口、非法 JSON 均不得访问上游。
		for _, tt := range []struct {
			name       string
			port, host string
			body       string
			wantStatus int
			wantCode   string
		}{
			{name: "over limit", port: "8080", host: testEntryHost, body: `{"model":"coding","extra":1}`, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "MODEL_REQUEST_TOO_LARGE"},
			{name: "unknown model", port: "8080", host: testEntryHost, body: `{"model":"other"}`, wantStatus: http.StatusNotFound, wantCode: "MODEL_NOT_FOUND"},
			{name: "other namespace", port: "8080", host: "gateway/team-b/public/listener/api", body: `{"model":"coding"}`, wantStatus: http.StatusNotFound, wantCode: "MODEL_NOT_FOUND"},
			{name: "other port", port: "8081", host: testEntryHost, body: `{"model":"coding"}`, wantStatus: http.StatusNotFound, wantCode: "MODEL_NOT_FOUND"},
			{name: "invalid JSON", port: "8080", host: testEntryHost, body: `{`, wantStatus: http.StatusBadRequest, wantCode: "MODEL_INVALID_ARGUMENT"},
		} {
			req := httptest.NewRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, strings.NewReader(tt.body))
			req.Header.Set(aidataplane.ListenerPortHeader, tt.port)
			req.Header.Set(aidataplane.HostNameHeader, tt.host)
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus || calls != 1 {
				t.Errorf("%s: status/calls = %d/%d, want %d/1", tt.name, rec.Code, calls, tt.wantStatus)
			}

			var errBody ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.Error.Code == nil || *errBody.Error.Code != tt.wantCode {
				t.Errorf("%s: error body = %s, want code %s", tt.name, rec.Body, tt.wantCode)
			}
		}

		// 未完成首次配置同步时返回 503。
		unloaded, _ := newTestProxy(t, transport, 1024, nil)
		rec := httptest.NewRecorder()
		unloaded.ServeHTTP(rec, newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, body))
		if rec.Code != http.StatusServiceUnavailable || calls != 1 {
			t.Errorf("unloaded status/calls = %d/%d, want 503/1", rec.Code, calls)
		}
	})
}

func TestProxyReadFailures(t *testing.T) {
	for _, mode := range []string{"read error", "compressed", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				called := false
				transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
					called = true
					return upstreamResponse(http.StatusNoContent, "", nil), nil
				})
				proxy, _ := newTestProxy(t, transport, 1024, nil, fixtureConfig(t))
				body := &failingBody{err: errors.New("sensitive request details")}
				request := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, "")
				request.Body = body
				wantStatus, wantReads := http.StatusBadRequest, 1

				switch mode {
				case "compressed":
					request.Header.Add("Content-Encoding", "identity")
					request.Header.Add("Content-Encoding", "gzip")
					wantStatus, wantReads = http.StatusUnsupportedMediaType, 0
				case "canceled":
					ctx, cancel := context.WithCancel(request.Context())
					cancel()
					request = request.WithContext(ctx)
					wantStatus = httpproxy.StatusClientClosedRequest
				}

				response := httptest.NewRecorder()
				proxy.ServeHTTP(response, request)

				if response.Code != wantStatus || called || body.reads != wantReads || strings.Contains(response.Body.String(), "sensitive") {
					t.Errorf("mode(%s) status/called/reads/body = %d/%t/%d/%s, want safe %d/false/%d",
						mode, response.Code, called, body.reads, response.Body, wantStatus, wantReads)
				}
			})
		})
	}
}

func TestProxyEnforcesConsumerKeyAndIsolatesUpstreamAuth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		config := fixtureConfig(t)
		proxy, source := newTestProxy(t, rejectUnexpectedRequest(t), 1024, nil, config)

		resources := xdstest.Resources(t, *config)
		authorizations := make(map[string]*aidataplanev1.Resource)
		for _, resource := range resources {
			if rule := resource.GetModelRule(); rule != nil {
				rule.RequireConsumerAuth = true
				origin := rule.Origin
				name := "model-authorization/" + origin.Namespace + "/" + origin.Name
				authorizations[name] = &aidataplanev1.Resource{
					Name: name,
					Payload: &aidataplanev1.Resource_ModelRouteAuthorization{
						ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
							Namespace: origin.Namespace, RouteName: origin.Name,
							Grants: []*aidataplanev1.ModelRouteGrant{{ConsumerName: "client-a", Models: []string{"coding"}}},
						},
					},
				}
				for _, target := range rule.GetTargets().GetTargets() {
					target.AuthenticationRef = "authentication/team-a/key"
					target.AuthenticationHeader = "Authorization"
					target.AuthenticationPrefix = "Bearer "
				}
			}
		}

		for _, authorization := range authorizations {
			resources = append(resources, authorization)
		}

		upstreamAuth := &aidataplanev1.Resource{
			Name: "authentication/team-a/key",
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
				ApiKey: "sk-upstream-provider",
			}},
		}
		clientKey := "sk-ig-consumer-virtual-key"
		sum := sha256.Sum256([]byte(clientKey))
		consumerKey := &aidataplanev1.Resource{
			Name: "consumer-key/team-a/client-a",
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
				Namespace: "team-a", Name: "client-a", KeyHash: hex.EncodeToString(sum[:]), ConsumerName: "client-a",
			}},
		}
		restrictedKey := "sk-ig-restricted-virtual-key"
		restrictedSum := sha256.Sum256([]byte(restrictedKey))
		restrictedConsumerKey := &aidataplanev1.Resource{
			Name: "consumer-key/team-a/client-restricted",
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
				Namespace: "team-a", Name: "client-restricted", KeyHash: hex.EncodeToString(restrictedSum[:]), ConsumerName: "client-restricted",
			}},
		}
		source.PublishResources(t, append(resources, upstreamAuth, consumerKey, restrictedConsumerKey))
		synctest.Wait()

		// 缺少密钥 -> 401 + WWW-Authenticate: Bearer。
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`))
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("missing key = (%d, %q), want 401 Bearer", rec.Code, rec.Header().Get("WWW-Authenticate"))
		}

		// 未授权模型 -> 403。
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		req.Header.Set("Authorization", "Bearer "+restrictedKey)
		rec = httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("restricted key status = %d, want 403", rec.Code)
		}

		// 合法密钥放行：出站只带上游凭据，绝不泄露下游密钥。
		calls := 0
		proxy.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if got := request.Header.Get("Authorization"); got != "Bearer sk-upstream-provider" {
				t.Errorf("outbound Authorization = %q, want Bearer sk-upstream-provider", got)
			}

			return upstreamResponse(http.StatusOK, `{}`, http.Header{"Content-Type": {"application/json"}}), nil
		})
		for _, path := range []string{aidataplane.ModelChatCompletionsPath, aidataplane.ModelResponsesPath} {
			req = newTrustedRequest(http.MethodPost, path, `{"model":"coding"}`)
			req.Header.Set("Authorization", "Bearer "+clientKey)
			rec = httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("authorized %s status = %d, want 200", path, rec.Code)
			}
		}

		if calls != 2 {
			t.Errorf("authorized outbound calls = %d, want 2", calls)
		}

		// 移除凭据后立刻失效。
		source.PublishResources(t, append(resources, upstreamAuth))
		synctest.Wait()
		proxy.client.Transport = rejectUnexpectedRequest(t)
		req = newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		req.Header.Set("Authorization", "Bearer "+clientKey)
		rec = httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("revoked key status = %d, want 401", rec.Code)
		}
	})
}

func TestProxyListModelsHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		proxy, _ := newTestProxy(t, rejectUnexpectedRequest(t), 1024, nil, fixtureConfig(t))
		for _, tt := range []struct {
			authorization string
			status        int
			challenge     string
			body          string
		}{
			{
				status: http.StatusOK,
				body:   `{"object":"list","data":[{"id":"coding","object":"model","created":1,"owned_by":"ingate"}]}`,
			},
			{
				authorization: "Bearer unknown-key",
				status:        http.StatusUnauthorized,
				challenge:     "Bearer",
				body:          `{"error":{"message":"invalid or expired API key","type":"invalid_request_error","param":null,"code":"MODEL_UNAUTHORIZED"}}`,
			},
		} {
			request := newTrustedRequest(http.MethodGet, aidataplane.ModelListPath, "")
			if tt.authorization != "" {
				request.Header.Set("Authorization", tt.authorization)
			}

			recorder := httptest.NewRecorder()
			proxy.ServeHTTP(recorder, request)

			if recorder.Code != tt.status || strings.TrimSpace(recorder.Body.String()) != tt.body {
				t.Errorf("GET models = %d %s, want %d %s", recorder.Code, recorder.Body, tt.status, tt.body)
			}

			if got := recorder.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Errorf("Cache-Control = %q, want private, no-store", got)
			}

			if got := recorder.Header().Get("WWW-Authenticate"); got != tt.challenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, tt.challenge)
			}
		}
	})
}

func TestWriteUpstreamResponseHeadersSSEAndTrailers(t *testing.T) {
	t.Run("strips hop-by-hop headers", func(t *testing.T) {
		body := &trackingBody{reader: strings.NewReader(`{"error":"provider limit"}`)}
		headers := http.Header{
			"Content-Type": {"application/json"}, "X-Provider": {"original"},
			"Connection": {"keep-alive, X-Private-Hop"}, "X-Private-Hop": {"private"},
			"Proxy-Connection": {"keep-alive"}, "Keep-Alive": {"timeout=1"},
			"Proxy-Authenticate": {"private"}, "Proxy-Authorization": {"private"},
			"Te": {"trailers"}, "Trailer": {"X-Internal"}, "Transfer-Encoding": {"chunked"}, "Upgrade": {"private"},
		}
		before := headers.Clone()
		upstream := &http.Response{StatusCode: http.StatusTooManyRequests, Header: headers, Body: body, ContentLength: 26}
		response := httptest.NewRecorder()

		if err := httpproxy.WriteUpstreamResponse(t.Context(), response, upstream, slog.Default()); err != nil {
			t.Fatal(err)
		}

		if response.Code != 429 || response.Body.String() != `{"error":"provider limit"}` || body.closes != 1 {
			t.Errorf("response = (%d, %s, closes %d)", response.Code, response.Body, body.closes)
		}

		want := http.Header{"Content-Type": {"application/json"}, "X-Provider": {"original"}}
		if diff := cmp.Diff(want, response.Header()); diff != "" {
			t.Errorf("headers mismatch (-want +got):\n%s", diff)
		}

		if diff := cmp.Diff(before, upstream.Header); diff != "" {
			t.Errorf("modified source headers (-want +got):\n%s", diff)
		}
	})

	t.Run("flushes SSE", func(t *testing.T) {
		upstream := upstreamResponse(http.StatusOK, "data: first\n\ndata: [DONE]\n\n", http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}})
		response := httptest.NewRecorder()

		if err := httpproxy.WriteUpstreamResponse(t.Context(), response, upstream, slog.Default()); err != nil {
			t.Fatal(err)
		}

		if !response.Flushed || response.Body.String() != "data: first\n\ndata: [DONE]\n\n" {
			t.Errorf("SSE flushed/body = %t/%q", response.Flushed, response.Body.String())
		}
	})

	t.Run("copies trailers after EOF", func(t *testing.T) {
		trailers := http.Header{"X-Checksum": nil}
		body := &trackingBody{reader: strings.NewReader("response"), onEOF: func() {
			trailers.Set("X-Checksum", "verified")
			trailers.Set("X-Late", "late value")
		}}
		upstream := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Trailer: trailers, Body: body, ContentLength: -1}
		response := httptest.NewRecorder()

		if err := httpproxy.WriteUpstreamResponse(t.Context(), response, upstream, slog.Default()); err != nil {
			t.Fatal(err)
		}

		result := response.Result()
		defer func() { _ = result.Body.Close() }()
		if result.Trailer.Get("X-Checksum") != "verified" || result.Trailer.Get("X-Late") != "late value" || body.closes != 1 {
			t.Errorf("trailers = (%v, closes %d)", result.Trailer, body.closes)
		}
	})

	t.Run("returns partial body error", func(t *testing.T) {
		cause := errors.New("interrupted upstream stream")
		body := &trackingBody{reader: io.MultiReader(strings.NewReader("data: first\n\n"), &failingBody{err: cause})}
		upstream := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body, ContentLength: -1}
		response := httptest.NewRecorder()

		err := httpproxy.WriteUpstreamResponse(t.Context(), response, upstream, slog.Default())
		if !errors.Is(err, cause) || body.closes != 1 || response.Body.String() != "data: first\n\n" {
			t.Errorf("interrupted error/closes/body = %v/%d/%q", err, body.closes, response.Body.String())
		}
	})
}

func TestModelRequestLoggingAndALSReporting(t *testing.T) {
	const (
		route  = "team-a/coding/rule/0/match/0"
		stream = "data: private-provider-event\n\n"
	)
	privateError := errors.New("private-upstream-error")
	for _, tt := range []struct {
		name      string
		operation string
		encoding  string
		port      string
		missingID bool
		logLevel  slog.Level
		transport logTransport
		want      modelLogRecord
	}{
		{
			name: "chat JSON with usage", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelDebug,
			transport: logTransport{contentType: "application/json", body: `{"private":"private-provider-content","usage":{"prompt_tokens":120,"completion_tokens":0}}`},
			want:      modelLogRecord{Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: testEntryHost, Route: route, InputTokens: json.RawMessage("120"), OutputTokens: json.RawMessage("0")},
		},
		{
			name: "responses SSE with usage", operation: aidataplane.ModelResponsesPath, port: "8080", logLevel: slog.LevelDebug,
			transport: logTransport{contentType: "text/event-stream", body: "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":7}}}\n\n"},
			want:      modelLogRecord{Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: testEntryHost, Route: route, InputTokens: json.RawMessage("11"), OutputTokens: json.RawMessage("7")},
		},
		{
			name: "responses stream interrupted", operation: aidataplane.ModelResponsesPath, port: "8080", logLevel: slog.LevelDebug,
			transport: logTransport{contentType: "text/event-stream", streamError: privateError, body: stream + "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":7}}}\n"},
			want:      modelLogRecord{Level: "ERROR", Code: 200, ListenerPort: 8080, Entry: testEntryHost, Route: route, Interrupted: true, Reason: "RESPONSE_INTERRUPTED", Latency: 0.05},
		},
		{
			name: "forward failure", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			transport: logTransport{forwardError: privateError},
			want:      modelLogRecord{Level: "ERROR", Code: 502, ListenerPort: 8080, Entry: testEntryHost, Route: route, Reason: "MODEL_FORWARD_FAILED"},
		},
		{
			name: "unsupported request encoding", operation: aidataplane.ModelChatCompletionsPath, port: "8080", encoding: "gzip", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 415, ListenerPort: 8080, Entry: testEntryHost, Reason: "MODEL_ENCODING_UNSUPPORTED"},
		},
		{
			name: "invalid entry", operation: aidataplane.ModelChatCompletionsPath, port: "invalid", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 400, Reason: "INVALID_MODEL_ENTRY"},
		},
		{
			name: "usage reported with debug disabled", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			transport: logTransport{contentType: "application/json", body: `{"usage":{"prompt_tokens":120,"completion_tokens":0}}`},
			want:      modelLogRecord{Code: 200, Route: route, InputTokens: json.RawMessage("120"), OutputTokens: json.RawMessage("0")},
		},
		{
			name: "missing request identity", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo, missingID: true,
			transport: logTransport{contentType: "application/json", body: `{}`},
			want:      modelLogRecord{Code: 200},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				reporter := new(fakeAccessLogReporter)
				logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.logLevel}))
				proxy, _ := newTestProxyWithLogger(t, tt.transport, 1024, logger, reporter, fixtureConfig(t))

				request := httptest.NewRequest(http.MethodPost, tt.operation+"?token=private-query", strings.NewReader(`{"model":"coding","private":"private-client-body"}`))
				request.Header.Set(aidataplane.ListenerPortHeader, tt.port)
				request.Header.Set(aidataplane.HostNameHeader, testEntryHost)
				request.Header.Set("Authorization", "Bearer private-client-key")
				request.Header.Set("Content-Encoding", tt.encoding)
				request.Header.Set(accesslog.StartTimeHeader, "2026-12-06T06:00:00Z")
				if !tt.missingID {
					request.Header.Set("X-Request-ID", "550e8400-e29b-41d4-a716-446655440000")
				}

				response := httptest.NewRecorder()
				var interrupted any
				func() {
					defer func() { interrupted = recover() }()
					proxy.ServeHTTP(response, request)
				}()

				var wantPanic any
				if tt.want.Interrupted {
					wantPanic = http.ErrAbortHandler
				}

				if response.Code != tt.want.Code || interrupted != wantPanic {
					t.Fatalf("status/abort = %d/%v, want %d/%v", response.Code, interrupted, tt.want.Code, wantPanic)
				}

				wantMissing := 0
				if tt.missingID || tt.port != "8080" {
					wantMissing = 1
				}

				if reporter.missing != wantMissing {
					t.Errorf("missing identities = %d, want %d", reporter.missing, wantMissing)
				}

				event := reporter.event
				if tt.port == "8080" && !tt.missingID {
					if event == nil || event.GetNamespace() != "team-a" || event.GetRouteName() != tt.want.Route ||
						event.GetReason() != tt.want.Reason || event.GetInterrupted() != tt.want.Interrupted {
						t.Errorf("access log = %v, want team-a, route %q, reason %q", event, tt.want.Route, tt.want.Reason)
					}

					if tt.want.InputTokens != nil && (event == nil || event.InputTokens == nil || event.OutputTokens == nil ||
						strconv.FormatUint(event.GetInputTokens(), 10) != string(tt.want.InputTokens) ||
						strconv.FormatUint(event.GetOutputTokens(), 10) != string(tt.want.OutputTokens)) {
						t.Errorf("ALS usage = %v, want %s/%s", event, tt.want.InputTokens, tt.want.OutputTokens)
					}
				} else if event != nil {
					t.Errorf("access log = %v, want no model event", event)
				}

				if tt.want.Level == "" {
					if output.Len() != 0 {
						t.Errorf("unexpected model log %q", &output)
					}

					return
				}

				if strings.Contains(output.String(), "private-") {
					t.Errorf("model log exposes private data: %s", &output)
				}

				var record modelLogRecord
				if err := json.NewDecoder(&output).Decode(&record); err != nil {
					t.Fatalf("decode model log: %v", err)
				}

				want := tt.want
				want.Message = "model request"
				want.Operation = tt.operation
				if want.InputTokens == nil {
					want.InputTokens = json.RawMessage("null")
					want.OutputTokens = json.RawMessage("null")
				}

				if diff := cmp.Diff(want, record); diff != "" {
					t.Errorf("model request log mismatch (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestModelAccessLogTruncatesModelNamesAndInterruptionReasons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		longModel := strings.Repeat("模", accesslog.MaxModelNameRunes+1)
		config := fixtureConfig(t)
		compiled := xdstest.CloneConfig(t, *config)
		compiled.Listeners[0].Hosts[0].ModelRoutes[0].Headers[0].Value = longModel
		compiled.Backends[0].ModelNameOverride = &longModel
		reporter := new(fakeAccessLogReporter)
		proxy, _ := newTestProxy(t, logTransport{contentType: "application/json", body: `{}`}, 4096, reporter, compiled)

		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"`+longModel+`"}`)
		req.Header.Set("X-Request-ID", "550e8400-e29b-41d4-a716-446655440000")
		req.Header.Set(accesslog.StartTimeHeader, "2026-12-06T06:00:00Z")
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)

		want := strings.Repeat("模", accesslog.MaxModelNameRunes)
		if reporter.event == nil || reporter.event.GetRequestedModel() != want || reporter.event.GetUpstreamModel() != want {
			t.Errorf("ALS model names = %v, want truncated to %d runes", reporter.event, accesslog.MaxModelNameRunes)
		}
	})

	canceled, stop := context.WithCancel(t.Context())
	stop()
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if httpproxy.InterruptionReason(canceled) != "REQUEST_CANCELED" ||
		httpproxy.InterruptionReason(expired) != "DEADLINE_EXCEEDED" ||
		httpproxy.InterruptionReason(t.Context()) != "RESPONSE_INTERRUPTED" {
		t.Error("interruptionReason did not distinguish cancellation, deadline, and upstream interruption")
	}
}

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	defer func() { _ = request.Body.Close() }()

	return f(request)
}

func (b *failingBody) Read([]byte) (int, error) {
	b.reads++

	return 0, b.err
}

func (b *failingBody) Close() error { return nil }

func (b *trackingBody) Read(data []byte) (int, error) {
	n, err := b.reader.Read(data)
	if errors.Is(err, io.EOF) && b.onEOF != nil {
		b.onEOF()
	}

	return n, err
}

func (b *trackingBody) Close() error {
	b.closes++

	return nil
}

func (b *entryBody) Read(p []byte) (int, error) {
	b.read = true

	return b.Reader.Read(p)
}

func (t logTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = request.Body.Close()
	if t.forwardError != nil {
		return nil, t.forwardError
	}

	var body io.Reader = strings.NewReader(t.body)
	length := int64(len(t.body))
	if t.streamError != nil {
		body = io.MultiReader(body, delayedReadError{err: t.streamError})
		length = -1
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {t.contentType}},
		Body:          io.NopCloser(body),
		ContentLength: length,
	}, nil
}

func (r delayedReadError) Read([]byte) (int, error) {
	time.Sleep(50 * time.Millisecond)

	return 0, r.err
}

func (r *fakeAccessLogReporter) EnqueueModel(e *alsv1.ModelLog) { r.event = e }
func (r *fakeAccessLogReporter) SkipMissingIdentity()           { r.missing++ }

func newTestProxy(
	t *testing.T,
	transport http.RoundTripper,
	maxBody int64,
	reporter AccessLogReporter,
	configs ...*aidataplane.Config,
) (*Proxy, *xdstest.Server) {
	t.Helper()

	return newTestProxyWithLogger(t, transport, maxBody, slog.New(slog.DiscardHandler), reporter, configs...)
}

func newTestProxyWithLogger(
	t *testing.T,
	transport http.RoundTripper,
	maxBody int64,
	logger *slog.Logger,
	reporter AccessLogReporter,
	configs ...*aidataplane.Config,
) (*Proxy, *xdstest.Server) {
	t.Helper()
	if len(configs) == 0 {
		client := xds.NewClient(nil, "test", logger)

		return New(Options{XDS: client, Client: &http.Client{Transport: transport}, MaxBodyBytes: maxBody, Logger: logger, Reporter: reporter}), nil
	}

	source := xdstest.New(t)
	source.Publish(t, *configs[0])
	client := xds.NewClient(source.Client, "test", logger)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(stopped client) error = %v, want context.Canceled", err)
		}
	})
	synctest.Wait()

	return New(Options{XDS: client, Client: &http.Client{Transport: transport}, MaxBodyBytes: maxBody, Logger: logger, Reporter: reporter}), source
}

func newTrustedRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set(aidataplane.ListenerPortHeader, "8080")
	request.Header.Set(aidataplane.HostNameHeader, testEntryHost)

	return request
}

func upstreamResponse(status int, body string, headers http.Header) *http.Response {
	return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func rejectUnexpectedRequest(t *testing.T) http.RoundTripper {
	t.Helper()

	return roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected upstream request")

		return nil, errors.New("unexpected upstream request")
	})
}

func fixtureConfig(t *testing.T) *aidataplane.Config {
	t.Helper()

	return xdstest.LoadFixture(t, "../../pkg/aidataplane/testdata/v1.json")
}

func decodeJSONBody(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode JSON body: %v", err)
	}

	return result
}

func TestProxyModelRateLimitExceededAndFailureModes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		buildResources := func(failureMode aidataplanev1.RateLimitFailureMode) []*aidataplanev1.Resource {
			resources := xdstest.Resources(t, *fixtureConfig(t))
			for _, res := range resources {
				if mr := res.GetModelRule(); mr != nil {
					mr.RequireConsumerAuth = true
					mr.RateLimit = &aidataplanev1.RateLimitConfig{
						FailureMode: failureMode,
						Rules: []*aidataplanev1.RateLimitRule{{
							Name:   "route-rpm",
							Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
							Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
							Limit:  60,
						}},
					}
				}
			}

			sum := sha256.Sum256([]byte("test-key"))
			resources = append(resources,
				&aidataplanev1.Resource{
					Name: "consumer-key/team-a/alice-key",
					Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
						Namespace:    "team-a",
						Name:         "alice-key",
						KeyHash:      hex.EncodeToString(sum[:]),
						ConsumerName: "alice",
						ConsumerUid:  "uid-alice",
					}},
				},
				&aidataplanev1.Resource{
					Name: "consumer-rate-limit/team-a/alice",
					Payload: &aidataplanev1.Resource_ConsumerRateLimit{ConsumerRateLimit: &aidataplanev1.ConsumerRateLimit{
						Namespace:   "team-a",
						ConsumerUid: "uid-alice",
						RateLimit: &aidataplanev1.RateLimitConfig{
							FailureMode: failureMode,
							Rules: []*aidataplanev1.RateLimitRule{{
								Name:   "consumer-rps",
								Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
								Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND,
								Limit:  5,
							}},
						},
					}},
				},
				&aidataplanev1.Resource{
					Name: "model-authorization/team-a/coding",
					Payload: &aidataplanev1.Resource_ModelRouteAuthorization{ModelRouteAuthorization: &aidataplanev1.ModelRouteAuthorization{
						Namespace: "team-a",
						RouteName: "coding",
						Grants:    []*aidataplanev1.ModelRouteGrant{{ConsumerName: "alice", Models: []string{"coding"}}},
					}},
				},
			)

			return resources
		}

		// 1. 超限返回 429 + Retry-After + OpenAI rate_limit_error + ALS RATE_LIMIT_EXCEEDED，不转发上游。
		policySvc := &fakeRateLimitService{
			reply: &policyv1.CheckLimitsReply{
				Allowed:         false,
				DeniedScope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
				DeniedSubjectId: "coding",
				DeniedRule:      "route-rpm",
				RetryAfter:      durationpb.New(1500 * time.Millisecond),
			},
		}
		reporter := &fakeAccessLogReporter{}
		proxy, source := newTestProxy(t, rejectUnexpectedRequest(t), 1024, reporter, fixtureConfig(t))
		proxy.rateLimiter = ratelimit.NewClient(policySvc, 50*time.Millisecond, slog.New(slog.DiscardHandler))
		source.PublishResources(t, buildResources(aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED))
		synctest.Wait()

		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555555")
		req.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))
		recorder := httptest.NewRecorder()
		proxy.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusTooManyRequests {
			t.Fatalf("ServeHTTP(rate limited) status = %d, want 429, body = %s", recorder.Code, recorder.Body.String())
		}

		if got := recorder.Header().Get("Retry-After"); got != "2" {
			t.Errorf("Retry-After = %q, want 2", got)
		}

		var errResp ErrorResponse
		if err := json.NewDecoder(recorder.Body).Decode(&errResp); err != nil {
			t.Fatalf("decode 429 error response: %v", err)
		}

		if errResp.Error.Type != "rate_limit_error" || errResp.Error.Code == nil || *errResp.Error.Code != "rate_limit_exceeded" {
			t.Errorf("429 error body = %+v, want type=rate_limit_error code=rate_limit_exceeded", errResp.Error)
		}

		if reporter.event == nil || reporter.event.Reason != "RATE_LIMIT_EXCEEDED" || reporter.event.ConsumerName != "alice" {
			t.Errorf("ALS event = %+v, want reason=RATE_LIMIT_EXCEEDED consumer=alice", reporter.event)
		}

		if len(policySvc.calls) != 1 || len(policySvc.calls[0].Targets) != 2 {
			t.Fatalf("policy calls = %v, want 1 call with route + consumer targets", policySvc.calls)
		}

		if policySvc.calls[0].Targets[0].SubjectId != "coding" || policySvc.calls[0].Targets[1].SubjectId != "uid-alice" {
			t.Errorf("policy targets = (%q, %q), want (coding, uid-alice)",
				policySvc.calls[0].Targets[0].SubjectId, policySvc.calls[0].Targets[1].SubjectId)
		}

		// 2. FailClosed 遇策略故障返回 503，不转发上游。
		policySvc.reply = nil
		policySvc.err = status.Error(codes.Unavailable, "redis down")
		recorder503 := httptest.NewRecorder()
		req503 := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		req503.Header.Set("Authorization", "Bearer test-key")
		proxy.ServeHTTP(recorder503, req503)

		if recorder503.Code != http.StatusServiceUnavailable {
			t.Fatalf("ServeHTTP(fail closed error) status = %d, want 503", recorder503.Code)
		}

		// 3. FailOpen 遇策略故障降级放行到上游。
		calledUpstream := false
		proxy.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calledUpstream = true
			return upstreamResponse(http.StatusOK, `{"ok":true}`, http.Header{"Content-Type": {"application/json"}}), nil
		})}
		source.PublishResources(t, buildResources(aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN))
		synctest.Wait()

		recorderOpen := httptest.NewRecorder()
		reqOpen := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		reqOpen.Header.Set("Authorization", "Bearer test-key")
		proxy.ServeHTTP(recorderOpen, reqOpen)

		if recorderOpen.Code != http.StatusOK || !calledUpstream {
			t.Fatalf("ServeHTTP(fail open error) = (status=%d, calledUpstream=%t), want (200, true)", recorderOpen.Code, calledUpstream)
		}

		// 4. 未配置 policy client 时同样遵循 FailClosed（503）与 FailOpen（200）。
		proxy.rateLimiter = nil
		source.PublishResources(t, buildResources(aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED))
		synctest.Wait()

		recorderNilClosed := httptest.NewRecorder()
		reqNilClosed := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		reqNilClosed.Header.Set("Authorization", "Bearer test-key")
		proxy.ServeHTTP(recorderNilClosed, reqNilClosed)
		if recorderNilClosed.Code != http.StatusServiceUnavailable {
			t.Fatalf("ServeHTTP(nil policy client, fail closed) status = %d, want 503", recorderNilClosed.Code)
		}

		calledUpstream = false
		source.PublishResources(t, buildResources(aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN))
		synctest.Wait()

		recorderNilOpen := httptest.NewRecorder()
		reqNilOpen := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		reqNilOpen.Header.Set("Authorization", "Bearer test-key")
		proxy.ServeHTTP(recorderNilOpen, reqNilOpen)
		if recorderNilOpen.Code != http.StatusOK || !calledUpstream {
			t.Fatalf("ServeHTTP(nil policy client, fail open) = (status=%d, calledUpstream=%t), want (200, true)", recorderNilOpen.Code, calledUpstream)
		}
	})
}

func TestProxyModelTokenQuotaStreamInjectionStrippingAndRecording(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resources := xdstest.Resources(t, *fixtureConfig(t))
		for _, res := range resources {
			if mr := res.GetModelRule(); mr != nil {
				mr.RateLimit = &aidataplanev1.RateLimitConfig{
					FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
					Rules: []*aidataplanev1.RateLimitRule{
						{
							Name:   "tpm",
							Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS,
							Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
							Limit:  1000,
						},
						{
							Name:   "tpd",
							Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS,
							Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY,
							Limit:  10000,
						},
					},
				}
			}
		}

		admittedAt := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		policySvc := &fakeRateLimitService{
			reply: &policyv1.CheckLimitsReply{
				Allowed:    true,
				AdmittedAt: timestamppb.New(admittedAt),
			},
		}

		ssePayload := "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
			"data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":8}}\n\n" +
			"data: [DONE]\n\n"

		var outboundIncludeUsage bool
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body struct {
				StreamOptions *struct {
					IncludeUsage bool `json:"include_usage"`
				} `json:"stream_options"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode outbound body: %v", err)
			}

			outboundIncludeUsage = body.StreamOptions != nil && body.StreamOptions.IncludeUsage

			return upstreamResponse(http.StatusOK, ssePayload, http.Header{"Content-Type": {"text/event-stream"}}), nil
		})

		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
		// reporter=nil：验证 Token 配额不再依赖 ALS/debug 日志开关。
		proxy, source := newTestProxyWithLogger(t, transport, 1024, logger, nil, fixtureConfig(t))
		proxy.rateLimiter = ratelimit.NewClient(policySvc, 50*time.Millisecond, logger)
		source.PublishResources(t, resources)
		synctest.Wait()

		// 1. 客户端未要求 include_usage：网关自动注入、采集并回写 20 tokens，同时对客户端透明移除纯用量尾块。
		req := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding","stream":true}`)
		req.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555557")
		req.Header.Set(accesslog.StartTimeHeader, admittedAt.Format(time.RFC3339Nano))
		recorder := httptest.NewRecorder()
		proxy.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusOK {
			t.Fatalf("ServeHTTP(stream token quota) status = %d, want 200", recorder.Code)
		}

		if !outboundIncludeUsage {
			t.Error("outbound request did not inject stream_options.include_usage=true")
		}

		gotBody := recorder.Body.String()
		if strings.Contains(gotBody, `"usage"`) {
			t.Errorf("client response leaked gateway-injected usage tail chunk: %s", gotBody)
		}

		if !strings.Contains(gotBody, `"content":"hi"`) || !strings.Contains(gotBody, "data: [DONE]") {
			t.Errorf("client response lost content or DONE marker: %s", gotBody)
		}

		if len(policySvc.recordCalls) != 1 || policySvc.recordCalls[0].Tokens != 20 || policySvc.recordCalls[0].EventId != "11111111-2222-3333-4444-555555555557" {
			t.Fatalf("RecordTokens calls = %+v, want 1 call with 20 tokens and request id", policySvc.recordCalls)
		}

		// 2. 客户端自己要求 include_usage=true：保留尾块原样返回，同时依然回写 20 tokens。
		reqExplicit := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding","stream":true,"stream_options":{"include_usage":true}}`)
		recorderExplicit := httptest.NewRecorder()
		proxy.ServeHTTP(recorderExplicit, reqExplicit)

		if !strings.Contains(recorderExplicit.Body.String(), `"prompt_tokens":12`) {
			t.Errorf("client response stripped explicitly requested usage chunk: %s", recorderExplicit.Body.String())
		}

		if len(policySvc.recordCalls) != 2 || policySvc.recordCalls[1].Tokens != 20 {
			t.Fatalf("RecordTokens calls after explicit include_usage = %+v, want 2 calls", policySvc.recordCalls)
		}

		// 3. 上游返回 200 但不带 usage：记 usage_unknown 告警，不回写 0 token。
		proxy.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return upstreamResponse(http.StatusOK, `{"id":"2","choices":[]}`, http.Header{"Content-Type": {"application/json"}}), nil
		})}
		reqNoUsage := newTrustedRequest(http.MethodPost, aidataplane.ModelChatCompletionsPath, `{"model":"coding"}`)
		recorderNoUsage := httptest.NewRecorder()
		proxy.ServeHTTP(recorderNoUsage, reqNoUsage)

		if len(policySvc.recordCalls) != 2 {
			t.Errorf("missing usage triggered RecordTokens: got %d calls, want 2", len(policySvc.recordCalls))
		}

		if !strings.Contains(logs.String(), `"usage_unknown"`) {
			t.Errorf("missing usage did not log usage_unknown warning: %s", logs.String())
		}
	})
}
