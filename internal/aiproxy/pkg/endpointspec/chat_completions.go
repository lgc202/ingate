// Package endpointspec 按客户端操作解析并校验 AI Proxy 请求。
// 本包不选择后端、不改写出站协议，也不负责 HTTP 读取或配置加载。
package endpointspec

// ParseChatCompletions parses a UTF-8 JSON object with a nonempty model name.
func ParseChatCompletions(body []byte) (*OpenAIRequest, error) {
	return parseOpenAIRequest(body)
}
