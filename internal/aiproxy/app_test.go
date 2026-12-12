package aiproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/model"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/aiproxy/xds/xdstest"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type runtimeADS struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	started chan struct{}
	stopped chan struct{}
}

func TestRunStartsUnixServerAndStopsConfigWatch(t *testing.T) {
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	watchStarted := make(chan struct{})
	watchStopped := make(chan struct{})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen(test ADS) error = %v", err)
	}

	grpcServer := grpc.NewServer()
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(grpcServer, &runtimeADS{started: watchStarted, stopped: watchStopped})
	var serving sync.WaitGroup
	serving.Go(func() {
		if err := grpcServer.Serve(listener); err != nil {
			t.Errorf("Serve(test ADS) error = %v", err)
		}
	})
	t.Cleanup(func() { grpcServer.Stop(); serving.Wait() })

	socket := filepath.Join(unixSocketDirectory(t), "ingress.sock")
	configFile := writeRuntimeConfig(t, socket, listener.Addr().String())
	result := make(chan error, 1)
	var worker sync.WaitGroup
	worker.Go(func() { result <- Run(ctx, configFile) })
	t.Cleanup(func() {
		cancel()
		worker.Wait()
	})

	select {
	case <-watchStarted:
	case err := <-result:
		t.Fatalf("Run(runtime config) returned before Watch started: %v", err)
	case <-deadline.Done():
		t.Fatal("Run(runtime config) did not start the configuration Watch")
	}

	client := newEnvoyClient(socket)

	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(deadline, http.MethodPost, "http://ingate-ai-ingress/v1/chat/completions", strings.NewReader(`{"model":"coding"}`))
	if err != nil {
		t.Fatalf("NewRequestWithContext(runtime ingress) error = %v", err)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do(runtime Unix ingress) error = %v", err)
	}

	if err := response.Body.Close(); err != nil {
		t.Errorf("Close(runtime response) error = %v", err)
	}

	if response.StatusCode != http.StatusBadRequest {
		t.Errorf("Run(runtime ingress without entry headers) status = %d, want 400", response.StatusCode)
	}

	cancel()

	select {
	case err := <-result:
		if err != nil {
			t.Errorf("Run(cancelled runtime) error = %v, want normal shutdown", err)
		}
	case <-deadline.Done():
		t.Fatal("Run(cancelled runtime) did not stop")
	}

	select {
	case <-watchStopped:
	case <-deadline.Done():
		t.Error("Run(cancelled runtime) left an API Watch request active")
	}

	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Run(cancelled runtime) socket path error = %v, want owned socket removed", err)
	}
}

func TestRunRejectsClientConfigBeforeBinding(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "ingress.sock")
	data := strings.ReplaceAll(validStartupYAML, "/run/ingate/ingress.sock", socket)
	data = strings.ReplaceAll(data, "127.0.0.1:18000", "invalid-address")
	configFile := writeStartupConfig(t, data)

	err := Run(t.Context(), configFile)
	if err == nil {
		t.Fatal("Run(invalid discovery address) error = nil, want startup failure")
	}

	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Run(invalid discovery address) socket path error = %v, want no bound socket", err)
	}
}

func TestRunRejectsLogFileBeforeCreatingDiscoveryClient(t *testing.T) {
	directory := t.TempDir()
	socket := filepath.Join(directory, "ingress.sock")
	data := strings.ReplaceAll(validStartupYAML, "/run/ingate/ingress.sock", socket)
	data += fmt.Sprintf("log:\n  outputs: [file]\n  file:\n    path: %q\n", directory)
	configFile := writeStartupConfig(t, data)

	err := Run(t.Context(), configFile)

	if err == nil || !strings.Contains(err.Error(), "initialize AI Proxy log") {
		t.Fatalf("Run(directory as log file) error = %v, want log initialization failure", err)
	}

	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Run(invalid log file) socket error = %v, want no bound socket", err)
	}
}

func TestRunRejectsCancelledContextBeforeLoading(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := Run(ctx, filepath.Join(t.TempDir(), "missing.yaml"))

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run(cancelled context) error = %v, want context.Canceled before config access", err)
	}
}

func TestAppStopTimeoutCancelsOpenStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ended := make(chan struct{})
	egress := unixListener(t, "egress.sock")
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "data: first\n\n"); err != nil {
			t.Errorf("WriteString(shutdown stream) error = %v", err)
			return
		}

		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush(shutdown stream) error = %v", err)
			return
		}

		<-r.Context().Done()
	})}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")
	compiled := xdstest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")

	source := xdstest.New(t)
	source.Publish(t, *compiled)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clientXDS := xds.NewClient(source.Client, "shutdown", logger)

	httpServer, closeIdle := newServer(serverOptions{
		listener:            ingress,
		xds:                 clientXDS,
		egressSocket:        egress.Addr().String(),
		maxRequestBodyBytes: 1024,
		logger:              logger,
	})
	t.Cleanup(closeIdle)
	app := newApp(ctx, 20*time.Millisecond, httpServer, logger)
	result := make(chan error, 1)
	var worker sync.WaitGroup
	worker.Go(func() { result <- runApp(ctx, app, clientXDS) })
	t.Cleanup(func() {
		cancel()
		worker.Wait()
	})
	if err := pollUntil(ctx, time.Second, func() bool {
		_, loaded := clientXDS.Snapshot()
		return loaded
	}); err != nil {
		t.Fatalf("Snapshot(shutdown test fixture) did not become available: %v", err)
	}

	client := newEnvoyClient(ingress.Addr().String())

	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-ingress/v1/chat/completions", strings.NewReader(`{"model":"coding","stream":true}`))
	if err != nil {
		t.Fatalf("NewRequestWithContext(shutdown test) error = %v", err)
	}

	request.Header.Set(aidataplane.EntryProtocolHeader, "model")
	request.Header.Set(aidataplane.ListenerPortHeader, "8080")
	request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do(shutdown stream) error = %v", err)
	}

	t.Cleanup(func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("Close(shutdown response) error = %v", err)
		}
	})
	first, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || first != "data: first\n" {
		t.Fatalf("ReadString(shutdown stream) = (%q, %v), want first event before upstream completion", first, err)
	}

	if err := app.Stop(); err != nil {
		t.Fatalf("Stop(application with open SSE) error = %v", err)
	}

	select {
	case err := <-result:
		if err != nil {
			t.Errorf("runApp(shutdown deadline) error = %v, want native HTTP force-close completion", err)
		}
	case <-ctx.Done():
		t.Fatal("runApp(shutdown deadline) did not terminate open SSE")
	}

	if ctx.Err() != nil {
		t.Error("runApp stopped because the outer test expired, not the configured shutdown timeout")
	}

	select {
	case <-ended:
	case <-ctx.Done():
		t.Error("shutdown timeout did not cancel the upstream Unix request")
	}

	if _, loaded := clientXDS.Snapshot(); loaded {
		t.Error("runApp returned before the xds.Client cleared its state")
	}
}

func TestNewHTTPServerConnectsModelPipeline(t *testing.T) {
	previousMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = previousMux })
	http.HandleFunc("/unintended-debug/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	var calls atomic.Int32
	egress := unixListener(t, "egress.sock")
	peerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("ReadAll(model pipeline) error = %v", err)
			return
		}

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(body, &fields); err != nil {
			t.Errorf("Unmarshal(model pipeline) error = %v", err)
			return
		}

		wantFields := map[string]json.RawMessage{"model": json.RawMessage(`"code-v2"`), "messages": json.RawMessage(`[]`)}
		if diff := cmp.Diff(wantFields, fields); diff != "" {
			t.Errorf("model pipeline body mismatch (-want +got):\n%s", diff)
		}

		const target = "ai/target/89e156575b7ce006e67a7a224b1bead8bbd66687565a338b1ccf82e70f566f18"
		if r.Header.Get(aidataplane.TargetHeader) != target || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("model pipeline target/path = %q/%q, want selected target and Chat Completions", r.Header.Get(aidataplane.TargetHeader), r.URL.Path)
		}

		if r.Header.Get(aidataplane.ListenerPortHeader) != "" || r.Header.Get(aidataplane.HostNameHeader) != "" {
			t.Errorf("model pipeline forwarded entry headers to egress: %v", r.Header)
		}

		w.WriteHeader(http.StatusAccepted)
		if _, err := io.WriteString(w, `{"accepted":true}`); err != nil {
			t.Errorf("WriteString(model response) error = %v", err)
		}
	})
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: peerHandler}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")

	synctest.Test(t, func(t *testing.T) {
		clientXDS := loadedConfig(t)
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: clientXDS, egressSocket: egress.Addr().String(), maxRequestBodyBytes: 1024, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"coding","messages":[]}`))
		request.Header.Set(aidataplane.EntryProtocolHeader, "model")
		request.Header.Set(aidataplane.ListenerPortHeader, "8080")
		request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
		response := httptest.NewRecorder()

		httpServer.ServeHTTP(response, request)

		if response.Code != http.StatusAccepted || response.Body.String() != `{"accepted":true}` || calls.Load() != 1 {
			t.Errorf("assembled model pipeline = (%d, %s, calls %d), want unchanged peer response and one call", response.Code, response.Body, calls.Load())
		}

		endpoint, err := httpServer.Endpoint()
		if err != nil || endpoint.Scheme != "unix" || endpoint.Path != ingress.Addr().String() {
			t.Errorf("Endpoint(assembled server) = (%v, %v), want supplied Unix listener", endpoint, err)
		}

		for _, tt := range []struct {
			name       string
			path       string
			body       string
			trusted    bool
			hostName   string
			wantStatus int
			wantCode   string
		}{
			{name: "missing entry", path: "/v1/chat/completions", body: `{"model":"coding"}`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_MODEL_ENTRY"},
			{name: "unknown model", path: "/v1/chat/completions", body: `{"model":"other"}`, trusted: true, wantStatus: http.StatusNotFound, wantCode: "MODEL_NOT_FOUND"},
			{name: "other namespace", path: "/v1/chat/completions", body: `{"model":"coding"}`, trusted: true, hostName: "gateway/team-b/public/listener/api", wantStatus: http.StatusNotFound, wantCode: "MODEL_NOT_FOUND"},
			{name: "oversized body", path: "/v1/chat/completions", body: strings.Repeat("x", 1025), trusted: true, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "MODEL_REQUEST_TOO_LARGE"},
			{name: "invalid JSON", path: "/v1/chat/completions", body: `{"model":`, trusted: true, wantStatus: http.StatusBadRequest, wantCode: "MODEL_INVALID_ARGUMENT"},
			{name: "unimplemented operation", path: "/v1/responses/resp_1", body: `{}`, trusted: true, wantStatus: http.StatusNotFound},
			// 路径与全局诊断 mux 的注册项相同，仍由模型入口返回协议错误。
			{name: "global diagnostic mux", path: "/unintended-debug/", body: `{}`, trusted: true, wantStatus: http.StatusNotFound},
		} {
			request := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(tt.body))
			request.Header.Set(aidataplane.EntryProtocolHeader, "model")
			request.Header.Set("x-ai-eg-model", "coding")
			request.Header.Set(aidataplane.TargetHeader, "spoofed")
			if tt.trusted {
				request.Header.Set(aidataplane.ListenerPortHeader, "8080")
				request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			}

			if tt.hostName != "" {
				request.Header.Set(aidataplane.HostNameHeader, tt.hostName)
			}

			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, request)

			if response.Code != tt.wantStatus || calls.Load() != 1 {
				t.Errorf("assembled model pipeline(%s) status/calls = %d/%d, want %d/1 without another peer call", tt.name, response.Code, calls.Load(), tt.wantStatus)
			}

			if tt.wantCode != "" {
				var result model.ErrorResponse
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
					t.Fatalf("decode local model error(%s): %v", tt.name, err)
				}

				if result.Error.Code == nil || *result.Error.Code != tt.wantCode || result.Error.Type != "invalid_request_error" || result.Error.Message == "" {
					t.Errorf("local model error(%s) = %+v, want invalid_request_error/%s", tt.name, result.Error, tt.wantCode)
				}
			}
		}
	})
}

func TestNewHTTPServerLocalUnavailableErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		loaded bool
		status int
		code   string
	}{
		{name: "configuration not loaded", status: 503, code: "MODEL_UNAVAILABLE"},
		{name: "egress socket unavailable", loaded: true, status: 502, code: "MODEL_FORWARD_FAILED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				logger := slog.New(slog.NewTextHandler(io.Discard, nil))
				clientXDS := xds.NewClient(nil, "test", logger)
				if tt.loaded {
					clientXDS = loadedConfig(t)
				}

				listener := unixListener(t, "ingress.sock")
				egress := filepath.Join(unixSocketDirectory(t), "private-egress.sock")
				httpServer, closeIdle := newServer(serverOptions{
					listener: listener, xds: clientXDS, egressSocket: egress, maxRequestBodyBytes: 1024, logger: logger,
				})
				t.Cleanup(closeIdle)
				request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"coding"}`))
				request.Header.Set(aidataplane.EntryProtocolHeader, "model")
				request.Header.Set(aidataplane.ListenerPortHeader, "8080")
				request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
				response := httptest.NewRecorder()

				httpServer.ServeHTTP(response, request)

				var result model.ErrorResponse
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
					t.Fatalf("decode unavailable error: %v", err)
				}

				if response.Code != tt.status || result.Error.Code == nil || *result.Error.Code != tt.code || result.Error.Type != "server_error" {
					t.Errorf("unavailable error = %d/%+v, want %d/server_error/%s", response.Code, result.Error, tt.status, tt.code)
				}

				if strings.Contains(response.Body.String(), "private-egress") || strings.Contains(response.Body.String(), "dial unix") {
					t.Errorf("unavailable error exposed socket details: %s", response.Body)
				}
			})
		})
	}
}

func TestModelPipelineStreamsBeforeCompletionAndCancelsUpstream(t *testing.T) {
	for _, tt := range []struct {
		name  string
		path  string
		event string
	}{
		{name: "Chat Completions", path: "/v1/chat/completions", event: "data: first\n\n"},
		{name: "Responses", path: "/v1/responses", event: "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testModelPipelineStream(t, tt.path, tt.event)
		})
	}
}

func (s *runtimeADS) DeltaAggregatedResources(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}

	close(s.started)
	defer close(s.stopped)
	if err := stream.Send(&discoveryv3.DeltaDiscoveryResponse{TypeUrl: aidataplanev1.ResourceType, Nonce: "empty"}); err != nil {
		return err
	}

	<-stream.Context().Done()

	return stream.Context().Err()
}

// testModelPipelineStream 在对端保持连接时读取完整首帧，再检查取消能到达出口。
func testModelPipelineStream(t *testing.T, operationPath, event string) {
	t.Helper()
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	ended := make(chan struct{})
	egress := unixListener(t, "egress.sock")
	peerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		if r.URL.Path != operationPath {
			t.Errorf("model stream path = %q, want %q", r.URL.Path, operationPath)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, event); err != nil {
			t.Errorf("WriteString(first event) error = %v", err)
			return
		}

		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush(first event) error = %v", err)
			return
		}

		<-r.Context().Done()
	})
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: peerHandler}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")

	synctest.Test(t, func(t *testing.T) {
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: loadedConfig(t), egressSocket: egress.Addr().String(), maxRequestBodyBytes: 1024, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		entry := &httptest.Server{Listener: ingress, Config: &http.Server{Handler: httpServer}}
		entry.Start()
		t.Cleanup(entry.Close)
		client := newEnvoyClient(ingress.Addr().String())

		t.Cleanup(client.CloseIdleConnections)
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-ingress"+operationPath, strings.NewReader(`{"model":"coding","stream":true}`))
		if err != nil {
			t.Fatalf("NewRequestWithContext(stream) error = %v", err)
		}

		request.Header.Set(aidataplane.EntryProtocolHeader, "model")
		request.Header.Set(aidataplane.ListenerPortHeader, "8080")
		request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")

		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("Do(stream) error = %v", err)
		}

		defer func() {
			if err := response.Body.Close(); err != nil {
				t.Errorf("Close(stream response) error = %v", err)
			}
		}()
		first := make([]byte, len(event))
		_, err = io.ReadFull(response.Body, first)

		if err != nil || string(first) != event {
			t.Fatalf("ReadFull(%s first event) = (%q, %v), want %q while upstream is still open", operationPath, first, err, event)
		}

		cancel()

		select {
		case <-ended:
		case <-deadline.Done():
			t.Error("client cancellation did not reach the Unix peer through Handler and Service")
		}
	})
}

// loadedConfig 在 synctest 中通过原生内存 ADS 服务驱动真实 xds.Client。
func loadedConfig(t *testing.T) *xds.Client {
	t.Helper()
	compiled := xdstest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")

	source := xdstest.New(t)
	source.Publish(t, *compiled)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clientXDS := xds.NewClient(source.Client, "test", logger)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- clientXDS.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(stopped xds.Client) error = %v, want context.Canceled", err)
		}
	})
	synctest.Wait()
	if _, loaded := clientXDS.Snapshot(); !loaded {
		t.Fatal("Snapshot(model pipeline) has no configuration, want loaded fixture")
	}

	return clientXDS
}

func pollUntil(ctx context.Context, timeout time.Duration, cond func() bool) error {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if cond() {
		return nil
	}

	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			return pollCtx.Err()
		case <-ticker.C:
			if cond() {
				return nil
			}
		}
	}
}

func writeRuntimeConfig(t *testing.T, socket, endpoint string) string {
	t.Helper()
	data := strings.ReplaceAll(validStartupYAML, "/run/ingate/ingress.sock", socket)
	data = strings.ReplaceAll(data, "127.0.0.1:18000", endpoint)

	return writeStartupConfig(t, data)
}

func unixListener(t *testing.T, name string) *net.UnixListener {
	t.Helper()
	directory := unixSocketDirectory(t)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(directory, name), Net: "unix"})
	if err != nil {
		t.Fatalf("ListenUnix(test listener) error = %v", err)
	}

	t.Cleanup(func() {
		if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("Close(test listener) error = %v", err)
		}
	})

	return listener
}

func unixSocketDirectory(t *testing.T) string {
	t.Helper()
	// MkdirTemp 明确创建私有目录；短前缀避免 macOS 的 Unix 路径长度限制。
	directory, err := os.MkdirTemp("", "ig-app-")
	if err != nil {
		t.Fatalf("MkdirTemp(Unix listener) error = %v", err)
	}

	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Errorf("RemoveAll(test socket directory) error = %v", err)
		}
	})

	return directory
}
