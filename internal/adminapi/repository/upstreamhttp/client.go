// Package upstreamhttp provides the HTTP transport used by upstream discovery.
package upstreamhttp

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const connectionTimeout = 5 * time.Second

type transport struct {
	base             *http.Transport
	serverName       string
	maxResponseBytes int64
}

// NewClient builds a bounded discovery client for a configured upstream.
func NewClient(settings *gatewayv1alpha1.BackendTLSSettings, maxResponseBytes int64) *http.Client {
	base := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: connectionTimeout}).DialContext,
		TLSHandshakeTimeout: connectionTimeout,
		DisableKeepAlives:   true,
	}
	var serverName string
	if settings != nil {
		serverName = settings.SNI
		base.TLSClientConfig = &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	}

	return &http.Client{
		Transport: &transport{base: base, serverName: serverName, maxResponseBytes: maxResponseBytes},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ErrorDetail 提取错误的诊断字段。HTTP 及 SDK 的自由文本可能包含上游原文。
func ErrorDetail(err error) string {
	if dnsError, ok := errors.AsType[*net.DNSError](err); ok {
		return dnsError.Error()
	}

	if verifyError, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return fmt.Sprintf("TLS certificate verification failed (%T)", verifyError.Err)
	}

	if recordError, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return recordError.Error()
	}

	if networkError, ok := errors.AsType[*net.OpError](err); ok {
		return networkError.Error()
	}

	if syntaxError, ok := errors.AsType[*json.SyntaxError](err); ok {
		return fmt.Sprintf("invalid JSON at byte %d", syntaxError.Offset)
	}

	if typeError, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return fmt.Sprintf("unexpected JSON value at byte %d (expected %s)", typeError.Offset, typeError.Type)
	}

	if limitError, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return fmt.Sprintf("response exceeds %d bytes", limitError.Limit)
	}

	if errors.Is(err, io.ErrUnexpectedEOF) {
		return io.ErrUnexpectedEOF.Error()
	}

	return fmt.Sprintf("%T", err)
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.serverName != "" {
		req = req.Clone(req.Context())
		req.Host = t.serverName
	}

	response, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	response.Body = http.MaxBytesReader(nil, response.Body, t.maxResponseBytes)

	return response, nil
}
