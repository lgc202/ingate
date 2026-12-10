package openai

import "bytes"

// usageEventStream 保留一个待分派的 SSE 事件。超过限制的事件丢弃到下一个空行。
type usageEventStream struct {
	event       []byte
	started     bool
	hasLineData bool
	skipLF      bool
	beyondLimit bool
	usage       *TokenUsage
}

func (s *usageEventStream) observe(chunk []byte, decode func([]byte) *TokenUsage) {
	for len(chunk) > 0 {
		if s.skipLF {
			s.skipLF = false
			if chunk[0] == '\n' {
				chunk = chunk[1:]
				continue
			}
		}

		end := bytes.IndexAny(chunk, "\r\n")
		if end < 0 {
			s.appendEvent(chunk)
			s.hasLineData = true

			return
		}

		if end == 0 && !s.hasLineData {
			s.finishEvent(decode)
		} else {
			s.appendEvent(chunk[:end])
			s.appendEvent([]byte{'\n'})
		}

		s.hasLineData = false
		s.skipLF = chunk[end] == '\r'
		chunk = chunk[end+1:]
	}
}

func (s *usageEventStream) appendEvent(chunk []byte) {
	if s.beyondLimit {
		return
	}

	if len(chunk) > maxUsageCaptureBytes-len(s.event) {
		s.event = nil
		s.beyondLimit = true

		return
	}

	s.event = append(s.event, chunk...)
}

func (s *usageEventStream) finishEvent(decode func([]byte) *TokenUsage) {
	if !s.beyondLimit {
		event := s.event
		if !s.started {
			event = bytes.TrimPrefix(event, []byte("\uFEFF"))
		}

		if data := eventData(event); bytes.Contains(data, []byte(`"usage"`)) {
			if usage := decode(data); usage != nil {
				s.usage = usage
			}
		}
	}

	s.started = true
	s.event = s.event[:0]
	s.beyondLimit = false
}

func eventData(event []byte) []byte {
	var data []byte
	for line := range bytes.SplitSeq(event, []byte{'\n'}) {
		field, value, _ := bytes.Cut(line, []byte{':'})
		if bytes.Equal(field, []byte("data")) {
			value = bytes.TrimPrefix(value, []byte{' '})
			data = append(data, value...)
			data = append(data, '\n')
		}
	}

	return data
}
