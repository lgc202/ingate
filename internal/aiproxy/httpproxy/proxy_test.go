package httpproxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIdentityEncoding(t *testing.T) {
	if !IdentityEncoding(http.Header{}) || !IdentityEncoding(http.Header{"Content-Encoding": {"identity"}}) {
		t.Error("IdentityEncoding rejected empty or identity encoding")
	}

	if IdentityEncoding(http.Header{"Content-Encoding": {"gzip"}}) {
		t.Error("IdentityEncoding accepted gzip encoding")
	}
}

func TestEndToEndHeadersStripsHopByHopAndNominatedHeaders(t *testing.T) {
	source := http.Header{
		"Connection":        {"Keep-Alive, X-Custom-Hop"},
		"Keep-Alive":        {"timeout=5"},
		"X-Custom-Hop":      {"drop-me"},
		"Transfer-Encoding": {"chunked"},
		"X-Request-Id":      {"keep-me"},
	}

	got := EndToEndHeaders(source)
	if got.Get("X-Request-Id") != "keep-me" {
		t.Fatalf("end-to-end header X-Request-Id = %q, want keep-me", got.Get("X-Request-Id"))
	}

	for _, stripped := range []string{"Connection", "Keep-Alive", "X-Custom-Hop", "Transfer-Encoding"} {
		if got.Get(stripped) != "" {
			t.Errorf("hop-by-hop header %q was not stripped", stripped)
		}
	}
}

func TestReadRequestBodyEnforcesLimit(t *testing.T) {
	recorder := httptest.NewRecorder()
	data, err := ReadRequestBody(t.Context(), recorder, io.NopCloser(strings.NewReader("hello")), 5)
	if err != nil || string(data) != "hello" {
		t.Fatalf("ReadRequestBody(within limit) = (%q, %v), want (hello, nil)", data, err)
	}

	_, err = ReadRequestBody(t.Context(), recorder, io.NopCloser(strings.NewReader("toolong")), 5)
	if !errors.Is(err, ErrRequestTooLarge) {
		t.Fatalf("ReadRequestBody(over limit) error = %v, want ErrRequestTooLarge", err)
	}
}

func TestWriteUpstreamResponseStreamsSSEAndTrailers(t *testing.T) {
	recorder := httptest.NewRecorder()
	upstream := &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: -1,
		Header: http.Header{
			"Content-Type": {"text/event-stream"},
			"Connection":   {"keep-alive"},
			"X-Upstream":   {"ok"},
		},
		Trailer: http.Header{
			"X-Checksum": {"abc123"},
		},
		Body: io.NopCloser(strings.NewReader("data: hello\n\n")),
	}

	if err := WriteUpstreamResponse(t.Context(), recorder, upstream, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("WriteUpstreamResponse() = %v", err)
	}

	if !recorder.Flushed || recorder.Code != http.StatusOK || recorder.Body.String() != "data: hello\n\n" {
		t.Fatalf("recorder = (flushed=%v code=%d body=%q)", recorder.Flushed, recorder.Code, recorder.Body.String())
	}

	if recorder.Header().Get("X-Upstream") != "ok" || recorder.Header().Get("Connection") != "" {
		t.Errorf("unexpected response headers: %v", recorder.Header())
	}

	if got := recorder.Result().Trailer.Get("X-Checksum"); got != "abc123" {
		t.Errorf("trailer X-Checksum = %q, want abc123", got)
	}
}

func TestInterruptionReason(t *testing.T) {
	if got := InterruptionReason(t.Context()); got != "RESPONSE_INTERRUPTED" {
		t.Errorf("active ctx reason = %q, want RESPONSE_INTERRUPTED", got)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := InterruptionReason(canceled); got != "REQUEST_CANCELED" {
		t.Errorf("canceled ctx reason = %q, want REQUEST_CANCELED", got)
	}
}
