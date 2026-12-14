package sse

import (
	"bytes"
	"io"
)

// StreamHandlers 定义 SSE 流转换器的事件、超长透传与正常结束回调。
type StreamHandlers struct {
	OnEvent    func(raw []byte, firstEvent, oversized bool)
	OnOverflow func(data []byte)
	OnEOF      func()
}

// StreamTransformer 将上游 SSE io.ReadCloser 拆帧并转换为下游字节流。
// 内部复用读缓冲与 bytes.Buffer，仅在正常 io.EOF 时触发尾部冲刷与 OnEOF 回调。
type StreamTransformer struct {
	src      io.ReadCloser
	splitter Splitter
	buf      [4096]byte
	out      bytes.Buffer
	eof      bool
	readErr  error
	handlers StreamHandlers
}

// NewStreamTransformer 创建基于指定上游流与事件回调的 SSE 流转换器。
func NewStreamTransformer(src io.ReadCloser, handlers StreamHandlers) *StreamTransformer {
	return &StreamTransformer{
		src:      src,
		handlers: handlers,
	}
}

// Write 将转换后的字节追加到输出缓冲，供回调写入下游响应。
func (t *StreamTransformer) Write(data []byte) {
	_, _ = t.out.Write(data)
}

// WriteString 将转换后的文本追加到输出缓冲，供回调写入下游响应。
func (t *StreamTransformer) WriteString(s string) {
	_, _ = t.out.WriteString(s)
}

// Read 从输出缓冲读取转换后的 SSE 数据，不足时按帧拉取上游输入。
func (t *StreamTransformer) Read(p []byte) (int, error) {
	if t.out.Len() > 0 {
		return t.out.Read(p)
	}

	if t.eof {
		return 0, t.readErr
	}

	for t.out.Len() == 0 && !t.eof {
		n, err := t.src.Read(t.buf[:])
		if n > 0 {
			t.splitter.Feed(t.buf[:n], t.handlers.OnOverflow, t.handlers.OnEvent)
		}

		if err != nil {
			if err == io.EOF {
				t.splitter.Finish(t.handlers.OnEvent)
				if t.handlers.OnEOF != nil {
					t.handlers.OnEOF()
				}
			}

			t.eof = true
			t.readErr = err
		}
	}

	if t.out.Len() > 0 {
		return t.out.Read(p)
	}

	return 0, t.readErr
}

// Close 关闭上游 SSE 流。
func (t *StreamTransformer) Close() error {
	return t.src.Close()
}
