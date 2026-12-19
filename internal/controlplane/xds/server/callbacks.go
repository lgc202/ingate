package server

import (
	"context"
	"log/slog"
	"sync"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

type callbacks struct {
	logger          *slog.Logger
	security        *Security
	allowInsecureAI bool
	onNACK          func(nodeID, typeURL, reason string)

	mu      sync.Mutex
	streams map[int64]*streamState
}

type streamState struct {
	nodeID    string
	responses map[string]responseState
	roles     map[string]bool
}

type responseState struct {
	nonce         string
	systemVersion string
}

func newCallbacks(logger *slog.Logger, security *Security, allowInsecureAI bool, onNACK func(nodeID, typeURL, reason string)) *callbacks {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &callbacks{
		logger:          logger,
		security:        security,
		allowInsecureAI: allowInsecureAI,
		onNACK:          onNACK,
		streams:         make(map[int64]*streamState),
	}
}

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

func (c *callbacks) OnDeltaStreamClosed(streamID int64, _ *corev3.Node) {
	c.mu.Lock()
	delete(c.streams, streamID)
	c.mu.Unlock()
}

func (c *callbacks) OnStreamDeltaRequest(streamID int64, request *discoveryv3.DeltaDiscoveryRequest) error {
	c.mu.Lock()
	stream := c.streams[streamID]
	var roles map[string]bool
	if stream != nil {
		roles = stream.roles
	}

	c.mu.Unlock()

	if err := authorizeDeltaRequest(c.security, c.allowInsecureAI, roles, request); err != nil {
		return err
	}

	nodeID, response := c.responseForRequest(streamID, request)
	if request.GetResponseNonce() == "" || !supportedResourceType(request.GetTypeUrl()) {
		return nil
	}

	if response.nonce != request.GetResponseNonce() {
		c.logger.Debug("xDS feedback has no matching response",
			"stream_id", streamID, "node_id", nodeID, "type_url", request.GetTypeUrl())

		return nil
	}

	if detail := request.GetErrorDetail(); detail != nil {
		// Envoy 可能在 Secret 的 NACK 错误消息中携带证书细节，禁止记录原文。
		errMsg := "<redacted>"
		if request.GetTypeUrl() != resourcev3.SecretType && request.GetTypeUrl() != gateway.AIResourceType {
			errMsg = detail.GetMessage()
		}

		c.logger.Error("xDS configuration rejected by dataplane",
			"stream_id", streamID,
			"node_id", nodeID,
			"type_url", request.GetTypeUrl(),
			"system_version", response.systemVersion,
			"error_code", detail.GetCode(),
			"error_message", errMsg,
		)

		if c.onNACK != nil {
			c.onNACK(nodeID, request.GetTypeUrl(), errMsg)
		}

		return nil
	}

	c.logger.Debug("xDS configuration acknowledged",
		"stream_id", streamID,
		"node_id", nodeID,
		"type_url", request.GetTypeUrl(),
		"system_version", response.systemVersion,
	)

	return nil
}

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
		state.responses[response.GetTypeUrl()] = responseState{
			nonce:         response.GetNonce(),
			systemVersion: response.GetSystemVersionInfo(),
		}
	}
}

func (c *callbacks) responseForRequest(streamID int64, request *discoveryv3.DeltaDiscoveryRequest) (string, responseState) {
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
	case resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType,
		resourcev3.EndpointType, resourcev3.SecretType,
		gateway.AIResourceType, gateway.EdgeResourceType:
		return true
	default:
		return false
	}
}
