package xds

import (
	"context"
	"sync"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/go-logr/logr"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

// callbacks 持有 Delta ADS 的流身份与 ACK/NACK 关联状态。
type callbacks struct {
	logger   logr.Logger
	security *Security

	// mu 保护 streams 及其中的状态；日志在解锁后写入。
	mu      sync.Mutex
	streams map[int64]*streamState
}

type streamState struct {
	nodeID    string
	responses map[string]responseState
	// roles 从已验证的 mTLS 身份取得，创建后只读；nil 表示开发通道。
	roles map[string]bool
}

type responseState struct {
	nonce         string
	systemVersion string
}

func newCallbacks(logger logr.Logger, security *Security) *callbacks {
	return &callbacks{
		logger:   logger,
		security: security,
		streams:  make(map[int64]*streamState),
	}
}

// OnDeltaStreamOpen 校验已启用的 mTLS 身份，再初始化角色与响应关联状态。
func (c *callbacks) OnDeltaStreamOpen(ctx context.Context, streamID int64, _ string) error {
	var roles map[string]bool
	if c.security != nil {
		var err error
		roles, err = c.security.authenticate(ctx)
		if err != nil {
			return err
		}
	}

	c.mu.Lock()
	c.streams[streamID] = &streamState{responses: make(map[string]responseState), roles: roles}
	c.mu.Unlock()

	return nil
}

// OnDeltaStreamClosed 删除流状态，重连不继承旧流的 nonce。
func (c *callbacks) OnDeltaStreamClosed(streamID int64, _ *corev3.Node) {
	c.mu.Lock()
	delete(c.streams, streamID)
	c.mu.Unlock()
}

// OnStreamDeltaRequest 先校验已认证流的订阅权限，再关联同流、同类型、同 nonce 的响应。
// Delta 无客户端整体版本，SystemVersionInfo 仅供诊断，不代表逐资源接受状态。
func (c *callbacks) OnStreamDeltaRequest(streamID int64, request *discoveryv3.DeltaDiscoveryRequest) error {
	if err := c.authorizeRequest(streamID, request); err != nil {
		return err
	}

	nodeID, response := c.responseForRequest(streamID, request)
	if request.GetResponseNonce() == "" || !supportedResourceType(request.GetTypeUrl()) {
		return nil
	}

	logger := c.logger.WithValues(
		"stream_id", streamID,
		"node_id", nodeID,
		"type_url", request.GetTypeUrl(),
		"nonce", request.GetResponseNonce(),
	)
	if response.nonce != request.GetResponseNonce() {
		logger.V(1).Info("xDS feedback has no matching response", "result", "unmatched")
		return nil
	}

	if detail := request.GetErrorDetail(); detail != nil {
		// Envoy 可能在 Secret 的错误详情里带上证书私钥。
		if request.GetTypeUrl() != resourcev3.SecretType {
			logger = logger.WithValues("error_message", detail.GetMessage())
		}

		logger.Error(nil, "xDS configuration rejected",
			"result", "nack",
			"system_version", response.systemVersion,
			"error_code", detail.GetCode(),
		)

		return nil
	}

	logger.V(1).Info("xDS configuration acknowledged",
		"result", "ack",
		"system_version", response.systemVersion,
	)

	return nil
}

// OnStreamDeltaResponse 记录进入发送链路的响应，不承诺 gRPC 发送成功或 Envoy 已安装。
func (c *callbacks) OnStreamDeltaResponse(
	streamID int64,
	_ *discoveryv3.DeltaDiscoveryRequest,
	response *discoveryv3.DeltaDiscoveryResponse,
) {
	if response.GetNonce() == "" || !supportedResourceType(response.GetTypeUrl()) {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if state := c.streams[streamID]; state != nil {
		// 每个活动流只保留已支持类型各自的最新响应；不持有 protobuf 指针。
		state.responses[response.GetTypeUrl()] = responseState{
			nonce:         response.GetNonce(),
			systemVersion: response.GetSystemVersionInfo(),
		}
	}
}

func (c *callbacks) responseForRequest(
	streamID int64,
	request *discoveryv3.DeltaDiscoveryRequest,
) (string, responseState) {
	nodeID := request.GetNode().GetId()
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.streams[streamID]
	if state == nil {
		return nodeID, responseState{}
	}

	if nodeID != "" {
		state.nodeID = nodeID
	} else {
		nodeID = state.nodeID
	}

	return nodeID, state.responses[request.GetTypeUrl()]
}

func supportedResourceType(typeURL string) bool {
	switch typeURL {
	case resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
		resourcev3.SecretType, aidataplanev1.ResourceType:
		return true
	default:
		return false
	}
}
