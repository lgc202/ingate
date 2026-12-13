// Package httpproxy 提供模型代理与 MCP 代理共用的流式 HTTP 转发与请求体读取原语。
package httpproxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"
)

const (
	// StatusClientClosedRequest 表示下游客户端在响应完成前主动取消了请求。
	StatusClientClosedRequest = 499

	copyBufferBytes = 32 * 1024
)

// ErrRequestTooLarge 表示请求体超过了配置的最大字节数限制。
var ErrRequestTooLarge = errors.New("request body too large")

var copyBufferPool = sync.Pool{
	New: func() any {
		buf := make([]byte, copyBufferBytes)
		return &buf
	},
}

type streamWriter struct {
	response   http.ResponseWriter
	controller *http.ResponseController
}

func (w streamWriter) Write(data []byte) (int, error) {
	n, err := w.response.Write(data)
	if err != nil {
		return n, err
	}

	return n, w.controller.Flush()
}

// IdentityEncoding 检查请求头是否仅声明未压缩的 identity 编码。
func IdentityEncoding(headers http.Header) bool {
	for _, encoding := range headers.Values("Content-Encoding") {
		if value := strings.TrimSpace(encoding); value != "" && !strings.EqualFold(value, "identity") {
			return false
		}
	}

	return true
}

// ReadRequestBody 在上限内读取请求正文，并把超限与 Context 取消归类为明确错误。
func ReadRequestBody(ctx context.Context, w http.ResponseWriter, body io.ReadCloser, limit int64) ([]byte, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, body, limit))
	if err == nil {
		return data, nil
	}

	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, ErrRequestTooLarge
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	return nil, err
}

// WriteUpstreamResponse 将上游响应头、流式/非流式正文及 Trailer 转发给下游。
func WriteUpstreamResponse(
	ctx context.Context,
	response http.ResponseWriter,
	upstream *http.Response,
	logger *slog.Logger,
) error {
	defer func() {
		if err := upstream.Body.Close(); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "Failed to close upstream response body", "err", err)
		}
	}()

	for name, values := range EndToEndHeaders(upstream.Header) {
		for _, value := range values {
			response.Header().Add(name, value)
		}
	}

	trailers := EndToEndHeaders(upstream.Trailer)
	for name := range trailers {
		response.Header().Add("Trailer", name)
	}

	response.WriteHeader(upstream.StatusCode)

	controller := http.NewResponseController(response)
	var destination io.Writer = response
	mediaType, _, mediaErr := mime.ParseMediaType(upstream.Header.Get("Content-Type"))
	if (mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")) || upstream.ContentLength < 0 {
		// 先交付响应头，即使上游尚未发送第一个事件也不会等待整条流结束。
		if err := controller.Flush(); err != nil {
			return err
		}

		destination = streamWriter{response: response, controller: controller}
	}

	bufPtr := copyBufferPool.Get().(*[]byte)
	defer copyBufferPool.Put(bufPtr)

	if _, err := io.CopyBuffer(destination, upstream.Body, *bufPtr); err != nil {
		return err
	}

	// Trailer 在读取到 EOF 后才完整；未提前声明的字段使用原生 TrailerPrefix。
	for name, values := range EndToEndHeaders(upstream.Trailer) {
		key := name
		if _, announced := trailers[name]; !announced {
			key = http.TrailerPrefix + name
		}

		response.Header()[key] = values
	}

	return nil
}

// EndToEndHeaders 克隆 Header 并移除全部逐跳（hop-by-hop）字段。
func EndToEndHeaders(source http.Header) http.Header {
	headers := source.Clone()
	for _, connection := range source.Values("Connection") {
		for name := range strings.SplitSeq(connection, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range [...]string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		headers.Del(name)
	}

	return headers
}

// InterruptionReason 将流式中断或取消的 Context 状态归类为访问日志原因码。
func InterruptionReason(ctx context.Context) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "DEADLINE_EXCEEDED"
	case errors.Is(ctx.Err(), context.Canceled):
		return "REQUEST_CANCELED"
	default:
		return "RESPONSE_INTERRUPTED"
	}
}
