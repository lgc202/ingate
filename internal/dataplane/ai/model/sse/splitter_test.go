package sse

import (
	"bytes"
	"testing"
)

func TestExtractDataInPlaceHandlesCRLFAndBOM(t *testing.T) {
	t.Parallel()

	raw := []byte("\uFEFFevent: message\r\ndata: {\"a\":1}\r\ndata: {\"b\":2}\r\n")
	got := ExtractData(raw, true)
	want := []byte("{\"a\":1}\n{\"b\":2}\n")
	if !bytes.Equal(got, want) {
		t.Fatalf("ExtractData() = %q, want %q", got, want)
	}

	// 验证裸 \r 与无空格冒号也能正确提取。
	rawCR := []byte("data:hello\rdata: world\r")
	gotCR := ExtractData(rawCR, false)
	wantCR := []byte("hello\nworld\n")
	if !bytes.Equal(gotCR, wantCR) {
		t.Fatalf("ExtractData(CR) = %q, want %q", gotCR, wantCR)
	}
}
