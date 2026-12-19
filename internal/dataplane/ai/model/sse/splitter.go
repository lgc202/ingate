// Package sse 提供按空行边界切分 SSE（Server-Sent Events）帧与提取 data 字段的纯字节流原语。
package sse

import "bytes"

// MaxEventBytes 限制单个待解析 SSE 事件的最大缓冲大小（1 MiB）。
const MaxEventBytes = 1 << 20

// Splitter 按 SSE 空行边界切分事件（兼容 \n、\r\n、\r），并限制单事件内存占用。
// 观测模式下可直接旁路读取；过滤/翻译模式下按完整事件回调处理。
type Splitter struct {
	pending     []byte
	started     bool
	hasLineData bool
	skipLF      bool
	blankCR     bool
	oversized   bool
}

// Feed 喂入一段原始字节，并在每个完整事件结束时调用 onEvent。
// 若单事件超过 MaxEventBytes，已缓冲与后续超限字节通过 onOverflow（非 nil 时）原样透出，
// 并在事件边界回调 onEvent(nil, firstEvent, true)。
func (s *Splitter) Feed(chunk []byte, onOverflow func([]byte), onEvent func(raw []byte, firstEvent, oversized bool)) {
	for len(chunk) > 0 {
		if s.blankCR {
			s.blankCR = false
			if chunk[0] == '\n' {
				s.appendBytes(chunk[:1], onOverflow)
				chunk = chunk[1:]
			}

			s.emit(onEvent)
			continue
		}

		if s.skipLF {
			s.skipLF = false
			if chunk[0] == '\n' {
				s.appendBytes(chunk[:1], onOverflow)
				chunk = chunk[1:]
				continue
			}
		}

		end := bytes.IndexAny(chunk, "\r\n")
		if end < 0 {
			s.appendBytes(chunk, onOverflow)
			s.hasLineData = true

			return
		}

		sep := chunk[end]
		if end == 0 && !s.hasLineData {
			s.appendBytes(chunk[:1], onOverflow)
			chunk = chunk[1:]
			if sep == '\r' {
				s.blankCR = true
			} else {
				s.emit(onEvent)
			}

			continue
		}

		s.appendBytes(chunk[:end+1], onOverflow)
		s.hasLineData = false
		chunk = chunk[end+1:]
		if sep == '\r' {
			s.skipLF = true
		}
	}
}

// Finish 在流到达 EOF 时冲刷尚未以空行结束的尾事件。
func (s *Splitter) Finish(onEvent func(raw []byte, firstEvent, oversized bool)) {
	if len(s.pending) > 0 || s.oversized {
		s.emit(onEvent)
	}
}

func (s *Splitter) appendBytes(data []byte, onOverflow func([]byte)) {
	if s.oversized {
		if onOverflow != nil {
			onOverflow(data)
		}

		return
	}

	if len(data) > MaxEventBytes-len(s.pending) {
		if onOverflow != nil {
			onOverflow(s.pending)
			onOverflow(data)
		}

		s.pending = s.pending[:0]
		s.oversized = true

		return
	}

	s.pending = append(s.pending, data...)
}

func (s *Splitter) emit(onEvent func(raw []byte, firstEvent, oversized bool)) {
	first := !s.started
	if s.oversized {
		onEvent(nil, first, true)
	} else {
		onEvent(s.pending, first, false)
	}

	s.pending = s.pending[:0]
	s.oversized = false
	s.started = true
}

// ExtractData 原位扫描单个原始 SSE 事件并拼接全部 data 字段，消除每帧多次 ReplaceAll 拷贝，首事件自动去除 UTF-8 BOM。
func ExtractData(raw []byte, firstEvent bool) []byte {
	event := raw
	if firstEvent {
		event = bytes.TrimPrefix(event, []byte("\uFEFF"))
	}

	var data []byte
	for len(event) > 0 {
		var line []byte
		idx := bytes.IndexAny(event, "\r\n")
		if idx < 0 {
			line = event
			event = nil
		} else {
			line = event[:idx]
			if event[idx] == '\r' && idx+1 < len(event) && event[idx+1] == '\n' {
				event = event[idx+2:]
			} else {
				event = event[idx+1:]
			}
		}

		field, value, found := bytes.Cut(line, []byte{':'})
		if found && bytes.Equal(field, []byte("data")) {
			value = bytes.TrimPrefix(value, []byte{' '})
			data = append(data, value...)
			data = append(data, '\n')
		}
	}

	return data
}
