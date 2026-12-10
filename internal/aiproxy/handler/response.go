package handler

import (
	"context"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/proxyhttp"
)

// streamWriter 在每次正文写入后刷新，不解析或改写 SSE 事件。
type streamWriter struct {
	response   http.ResponseWriter
	controller *http.ResponseController
}

// writeUpstreamResponse 接管响应 Body，只负责 HTTP 写回，不重新选路或发起网络请求。
// 正文或 Flush 失败原样返回，由协议 Handler 中断已经开始的响应。
func writeUpstreamResponse(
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

	headers := proxyhttp.EndToEndHeaders(upstream.Header)
	for name, values := range headers {
		for _, value := range values {
			response.Header().Add(name, value)
		}
	}

	trailers := proxyhttp.EndToEndHeaders(upstream.Trailer)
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

	if _, err := io.Copy(destination, upstream.Body); err != nil {
		return err
	}

	// Trailer 在读取到 EOF 后才完整；未提前声明的字段使用原生 TrailerPrefix。
	for name, values := range proxyhttp.EndToEndHeaders(upstream.Trailer) {
		key := name
		if _, announced := trailers[name]; !announced {
			key = http.TrailerPrefix + name
		}

		response.Header()[key] = values
	}

	return nil
}

func (w streamWriter) Write(data []byte) (int, error) {
	n, err := w.response.Write(data)
	if err != nil {
		return n, err
	}

	return n, w.controller.Flush()
}

// identityEncoding accepts an unencoded request body or an explicit identity encoding.
func identityEncoding(headers http.Header) bool {
	for _, encoding := range headers.Values("Content-Encoding") {
		if value := strings.TrimSpace(encoding); value != "" && !strings.EqualFold(value, "identity") {
			return false
		}
	}

	return true
}
