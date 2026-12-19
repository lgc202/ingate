package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestContentBlockRoundTripPreservesEmptyText(t *testing.T) {
	blocks := []ContentBlock{
		NewTextBlock(""),
		NewTextBlock("hello"),
		NewThinkingBlock("step 1"),
		NewImageBlock(ImageSource{Type: "base64", MediaType: "image/png", Data: "AAAA"}),
		NewToolUseBlock("toolu_1", "lookup", json.RawMessage(`{"q":"go"}`)),
		NewToolResultBlock("toolu_1", "result"),
	}

	encoded, err := json.Marshal(blocks)
	if err != nil {
		t.Fatalf("Marshal(blocks) error = %v", err)
	}

	// 空文本块必须保留 "text":""，不能被 omitempty 省去导致 Anthropic 400。
	var rawBlocks []map[string]any
	if err := json.Unmarshal(encoded, &rawBlocks); err != nil {
		t.Fatalf("Unmarshal(rawBlocks) error = %v", err)
	}

	if text, exists := rawBlocks[0]["text"]; !exists || text != "" {
		t.Errorf("empty text block JSON = %v, want explicit empty string text field", rawBlocks[0])
	}

	var decoded []ContentBlock
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal(blocks) error = %v", err)
	}

	if diff := cmp.Diff(blocks, decoded); diff != "" {
		t.Errorf("ContentBlock round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestFlexibleSystemMessageAndToolResultFormats(t *testing.T) {
	raw := `{
		"model": "claude-sonnet-4-6",
		"max_tokens": 256,
		"system": "Be concise.",
		"messages": [
			{"role": "user", "content": "hi"},
			{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "toolu_1", "content": [{"type": "text", "text": "line1"}, {"type": "text", "text": "line2"}]}]}
		]
	}`

	var req MessageRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("Unmarshal(MessageRequest) error = %v", err)
	}

	if got := req.System.Text(); got != "Be concise." {
		t.Errorf("System.Text() = %q, want Be concise.", got)
	}

	if len(req.Messages) != 2 || len(req.Messages[0].Content) != 1 || req.Messages[0].Content[0].Text == nil || req.Messages[0].Content[0].Text.Text != "hi" {
		t.Errorf("Messages[0] = %+v, want single text block hi", req.Messages[0])
	}

	tr := req.Messages[1].Content[0].ToolResult
	if tr == nil || tr.ToolUseID != "toolu_1" || string(tr.Content) != "line1line2" {
		t.Errorf("ToolResult = %+v, want toolu_1 / line1line2", tr)
	}
}

func TestUsageTotalInputTokensIncludesCacheTokens(t *testing.T) {
	usage := &Usage{
		InputTokens:              new(uint64(100)),
		CacheCreationInputTokens: new(uint64(40)),
		CacheReadInputTokens:     new(uint64(15)),
		OutputTokens:             new(uint64(25)),
	}
	got := usage.TotalInputTokens()
	if got == nil || *got != 155 {
		t.Errorf("TotalInputTokens() = %v, want 155", got)
	}

	if empty := (&Usage{OutputTokens: new(uint64(5))}).TotalInputTokens(); empty != nil {
		t.Errorf("TotalInputTokens(output only) = %v, want nil", *empty)
	}
}
