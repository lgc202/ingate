package openai

// ModelList 是 OpenAI 模型列表响应。
type ModelList struct {
	Object string  `json:"object"`
	Data   []Model `json:"data"`
}

// Model 是模型列表中的一项。
type Model struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}
