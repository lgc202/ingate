package mcpprotocol

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// catalogEventReader 在向下游交付之前校验并过滤完整事件，响应流始终只保留一个事件。
type catalogEventReader struct {
	scanner   *bufio.Scanner
	filter    func([]byte) ([]byte, error)
	pending   []byte
	firstLine bool
}

func (r *catalogEventReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	if len(r.pending) == 0 {
		event, err := r.readEvent()
		if err != nil {
			return 0, err
		}

		r.pending = event
	}

	n := copy(p, r.pending)
	r.pending = r.pending[n:]

	return n, nil
}

func (r *catalogEventReader) readEvent() ([]byte, error) {
	var fields, data []byte
	var size int
	for r.scanner.Scan() {
		line := r.scanner.Bytes()
		if r.firstLine {
			line = bytes.TrimPrefix(line, []byte("\ufeff"))
			r.firstLine = false
		}

		if len(line) == 0 {
			if len(data) != 0 {
				filtered, err := r.filter(data[:len(data)-1])
				if err != nil {
					return nil, err
				}

				fields = append(fields, "data: "...)
				fields = append(fields, filtered...)
				fields = append(fields, '\n')
			}

			return append(fields, '\n'), nil
		}

		size += len(line) + 1
		if size > maxCatalogBytes {
			return nil, errors.New("MCP catalog event exceeds size limit")
		}

		field, value, _ := bytes.Cut(line, []byte(":"))
		if bytes.Equal(field, []byte("data")) {
			data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
			data = append(data, '\n')
		} else {
			fields = append(fields, line...)
			fields = append(fields, '\n')
		}
	}

	if err := r.scanner.Err(); err != nil {
		return nil, err
	}

	if size != 0 {
		return nil, io.ErrUnexpectedEOF
	}

	return nil, io.EOF
}

// splitEventLine 按 SSE 规范识别 CRLF、LF 和 CR 三种行结束符。
func splitEventLine(data []byte, atEOF bool) (int, []byte, error) {
	ending := bytes.IndexAny(data, "\r\n")
	if ending < 0 {
		if atEOF && len(data) != 0 {
			return len(data), data, nil
		}

		return 0, nil, nil
	}

	end := ending + 1
	if data[ending] == '\r' {
		if end == len(data) && !atEOF {
			return 0, nil, nil
		}

		if end < len(data) && data[end] == '\n' {
			end++
		}
	}

	return end, data[:ending], nil
}
