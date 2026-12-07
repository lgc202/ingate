package handler

import (
	"context"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/apischema/openai"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/service/modelproxy"
)

type entryKey struct{}

type modelRequestLogKey struct{}

type mcpRequestLogKey struct{}

// entry 是受信任入站适配层确定的本次请求入口，不承载可变配置。
type entry struct {
	port     int32
	hostName string
}

// ModelRequestLog 保存本次模型访问记录的字段，由同一个入站请求依次填写。
// StatusCode 是准备写出的 HTTP 状态，流中断时仍可能是 200。
type ModelRequestLog struct {
	modelproxy.ResolvedRoute
	ListenerPort int32
	EntryName    string
	Namespace    string
	StatusCode   int
	Reason       string
	Usage        *openai.TokenUsage
	CaptureUsage bool
}

// MCPRequestLog 保存本次 MCP 访问记录的字段，由同一个入站请求依次填写。
// StatusCode 是准备写出的 HTTP 状态，流中断时仍可能是 200。
type MCPRequestLog struct {
	mcpproxy.ResolvedRoute
	ListenerPort int32
	EntryName    string
	Namespace    string
	StatusCode   int
	Reason       string
}

// WithEntry 将已确定的 Listener 端口和 Host 完整编译标识关联到本次请求。
// 只能由受信任入站适配层调用，不能直接照抄客户端 Header；本函数本身不执行认证。
// Server 在受保护的 Unix 入口解析 aidataplane 定义的 Header 后调用本函数。
func WithEntry(ctx context.Context, port int32, hostName string) context.Context {
	return context.WithValue(ctx, entryKey{}, entry{port: port, hostName: hostName})
}

// WithModelRequestLog 将访问记录传给入口适配、响应写回和错误编码。
func WithModelRequestLog(ctx context.Context, record *ModelRequestLog) context.Context {
	return context.WithValue(ctx, modelRequestLogKey{}, record)
}

// ModelRequestLogFromContext 读取 Server 为本次模型请求分配的记录。
func ModelRequestLogFromContext(ctx context.Context) *ModelRequestLog {
	record, _ := ctx.Value(modelRequestLogKey{}).(*ModelRequestLog)

	return record
}

// WithMCPRequestLog 将 MCP 访问记录传给入口适配、响应写回和错误编码。
func WithMCPRequestLog(ctx context.Context, record *MCPRequestLog) context.Context {
	return context.WithValue(ctx, mcpRequestLogKey{}, record)
}

// MCPRequestLogFromContext 读取 Server 为本次 MCP 请求分配的记录。
func MCPRequestLogFromContext(ctx context.Context) *MCPRequestLog {
	record, _ := ctx.Value(mcpRequestLogKey{}).(*MCPRequestLog)

	return record
}

// entryFromContext 读取受信任入口；缺失或类型不符时返回 false，由各 Handler 映射自己的错误。
func entryFromContext(ctx context.Context) (entry, bool) {
	value, ok := ctx.Value(entryKey{}).(entry)

	return value, ok
}
