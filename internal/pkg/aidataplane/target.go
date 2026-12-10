package aidataplane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// TargetHeader 只在受保护的 Go → Envoy 出口上传递已选目标，不能从客户端透传。
const TargetHeader = "x-ingate-ai-target"

// ModelTargetName 绑定协议配置和网络后端身份。端点和 TLS 由独立 Cluster 更新。
func ModelTargetName(backend Backend, network NetworkBackend) (string, error) {
	if backend.NetworkBackendName != network.Name || network.Name == "" {
		return "", fmt.Errorf("model backend %q does not reference network backend %q", backend.Name, network.Name)
	}

	data, err := json.Marshal(backend)
	if err != nil {
		return "", fmt.Errorf("encode model target: %w", err)
	}

	sum := sha256.Sum256(data)

	return "ai/target/" + hex.EncodeToString(sum[:]), nil
}

// MCPTargetName 以稳定的网络后端身份命名 MCP 出口。
func MCPTargetName(network NetworkBackend) (string, error) {
	if network.Name == "" {
		return "", errors.New("MCP network backend name must be nonempty")
	}

	sum := sha256.Sum256([]byte(network.Name))

	return "ai/mcp-target/" + hex.EncodeToString(sum[:]), nil
}
