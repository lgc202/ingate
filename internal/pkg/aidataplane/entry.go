package aidataplane

import (
	"net/http"
	"strconv"
)

const (
	// ResourceType 是 AI Proxy 配置资源共用的 xDS 类型标识。
	ResourceType = "type.googleapis.com/aidataplane.v1.Resource"
	// SharedDataPlaneCluster 标识当前共享 Envoy 与 AI Proxy 所属的数据面组。
	SharedDataPlaneCluster = "ingate-shared-data-plane"
)

const (
	// EntryProtocolHeader 标识 Envoy 已选择的模型或 MCP 入口，必须覆盖客户端值。
	EntryProtocolHeader = "x-ingate-ai-entry-protocol"
	// ListenerPortHeader 标识 Envoy 已匹配的公共 Listener 端口。
	// 仅由受保护的 Go Unix 入口采信；Envoy 必须覆盖客户端提供的值。
	ListenerPortHeader = "x-ingate-ai-listener-port"
	// HostNameHeader 标识 Envoy 已匹配的 Host 完整编译名称，不是客户端 Host。
	// 与 ListenerPortHeader 一起定位入口，不授予访问权限。
	HostNameHeader = "x-ingate-ai-host"
	// EntrySchemeHeader 由 Envoy 覆盖，用于 MCP 校验外部 Origin。
	EntrySchemeHeader = "x-ingate-ai-entry-scheme"
)

const (
	// ModelChatCompletionsPath 是 Go 入口固定注册的 Chat Completions 创建路径。
	ModelChatCompletionsPath = "/v1/chat/completions"
	// ModelResponsesPath 是 Go 入口固定注册的 Responses 创建路径。
	// Envoy 必须为所有模型创建路径生成同一精确路径；同一 Host 启用模型路由时，MCPRoute 不得与它们冲突。
	ModelResponsesPath = "/v1/responses"
	// ModelMessagesPath 是 Go 入口固定注册的 Anthropic Messages 创建路径。
	ModelMessagesPath = "/v1/messages"
	// ModelListPath 是模型入口列出对外模型的固定路径。
	ModelListPath = "/v1/models"
)

// Entry 表示受保护 Unix 入口上由 Envoy 写入的可信监听器端口与编译 Host 标识。
type Entry struct {
	Port     int32
	HostName string
}

// ParseEntry 从受保护 Unix 入口的 Header 中解析可信入口坐标。
func ParseEntry(header http.Header) (Entry, bool) {
	hostName := header.Get(HostNameHeader)
	port, err := strconv.ParseUint(header.Get(ListenerPortHeader), 10, 16)
	if err != nil || port == 0 || hostName == "" {
		return Entry{}, false
	}

	return Entry{Port: int32(port), HostName: hostName}, true
}
