package handler

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	resourcecrud "github.com/lgc202/ingate/internal/adminapi/service/resource"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	_ adminv1.GatewayServiceServer     = (*GatewayHandler)(nil)
	_ adminv1.GatewayServiceHTTPServer = (*GatewayHandler)(nil)
)

// GatewayHandler 实现 Gateway 的 gRPC 和 HTTP 协议入口。
type GatewayHandler struct {
	adminv1.UnimplementedGatewayServiceServer

	service *resourcecrud.CRUD[gatewayv1alpha1.GatewaySpec, resourcecrud.ListParams]
}

// NewGateway 创建网关协议入口，复用注入的业务服务。
func NewGateway(service *resourcecrud.CRUD[gatewayv1alpha1.GatewaySpec, resourcecrud.ListParams]) *GatewayHandler {
	return &GatewayHandler{service: service}
}

// CreateGateway 创建 Gateway。
func (h *GatewayHandler) CreateGateway(
	ctx context.Context,
	req *adminv1.CreateGatewayRequest,
) (*adminv1.CreateGatewayReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.GatewaySpec{
		DisplayName: req.GetDisplayName(),
		Listeners:   gatewayListenersFromProto(req.GetListeners()),
	})
	if err != nil {
		return nil, errno.Gateway.From(err)
	}

	return &adminv1.CreateGatewayReply{Gateway: gatewayToProto(created)}, nil
}

// GetGateway 读取指定 Gateway。
func (h *GatewayHandler) GetGateway(
	ctx context.Context,
	req *adminv1.GetGatewayRequest,
) (*adminv1.GetGatewayReply, error) {
	gateway, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.Gateway.From(err)
	}

	return &adminv1.GetGatewayReply{Gateway: gatewayToProto(gateway)}, nil
}

// ListGateways 分页列出 Gateway。
func (h *GatewayHandler) ListGateways(
	ctx context.Context,
	req *adminv1.ListGatewaysRequest,
) (*adminv1.ListGatewaysReply, error) {
	page, err := h.service.List(ctx, resourcecrud.ListParams{
		Namespace:   req.GetNamespace(),
		PageSize:    req.GetPageSize(),
		PageNum:     req.GetPageNum(),
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, errno.Gateway.From(err)
	}

	gateways := make([]*adminv1.Gateway, len(page.Items))
	for i, gateway := range page.Items {
		gateways[i] = gatewayToProto(gateway)
	}

	return &adminv1.ListGatewaysReply{Gateways: gateways, TotalCount: page.TotalCount}, nil
}

// UpdateGateway 完整替换 Gateway 的可编辑配置。
func (h *GatewayHandler) UpdateGateway(
	ctx context.Context,
	req *adminv1.UpdateGatewayRequest,
) (*adminv1.UpdateGatewayReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.GatewaySpec{
		DisplayName: req.GetDisplayName(),
		Listeners:   gatewayListenersFromProto(req.GetListeners()),
	})
	if err != nil {
		return nil, errno.Gateway.From(err)
	}

	return &adminv1.UpdateGatewayReply{Gateway: gatewayToProto(updated)}, nil
}

// DeleteGateway 删除指定 Gateway。
func (h *GatewayHandler) DeleteGateway(
	ctx context.Context,
	req *adminv1.DeleteGatewayRequest,
) (*adminv1.DeleteGatewayReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.Gateway.From(err)
	}

	return &adminv1.DeleteGatewayReply{}, nil
}

func gatewayListenersFromProto(items []*adminv1.Listener) []gatewayv1alpha1.Listener {
	listeners := make([]gatewayv1alpha1.Listener, len(items))
	for i, listener := range items {
		listeners[i] = gatewayv1alpha1.Listener{
			Name:     listener.GetName(),
			Protocol: gatewayProtocolFromProto(listener.GetProtocol()),
			Port:     listener.GetPort(),
			Hostname: listener.GetHostname(),
			TLS:      listenerTLSFromProto(listener.GetTls()),
		}
	}

	return listeners
}

func gatewayProtocolFromProto(protocol adminv1.ListenerProtocol) gatewayv1alpha1.Protocol {
	if protocol == adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTP {
		return gatewayv1alpha1.ProtocolHTTP
	}

	if protocol == adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTPS {
		return gatewayv1alpha1.ProtocolHTTPS
	}

	return ""
}

func gatewayToProto(gateway resourcecrud.Resource[gatewayv1alpha1.GatewaySpec]) *adminv1.Gateway {
	listeners := make([]*adminv1.Listener, len(gateway.Spec.Listeners))
	for i, listener := range gateway.Spec.Listeners {
		listeners[i] = &adminv1.Listener{
			Name:     listener.Name,
			Protocol: gatewayProtocolToProto(listener.Protocol),
			Port:     listener.Port,
			Hostname: listener.Hostname,
			Tls:      listenerTLSToProto(listener.TLS),
		}
	}

	return &adminv1.Gateway{
		Namespace:   gateway.Namespace,
		Name:        gateway.Name,
		DisplayName: gateway.Spec.DisplayName,
		Listeners:   listeners,
		CreateTime:  timestamppb.New(gateway.CreateTime),
		Version:     gateway.Version,
	}
}

func gatewayProtocolToProto(protocol gatewayv1alpha1.Protocol) adminv1.ListenerProtocol {
	if protocol == gatewayv1alpha1.ProtocolHTTP {
		return adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTP
	}

	if protocol == gatewayv1alpha1.ProtocolHTTPS {
		return adminv1.ListenerProtocol_LISTENER_PROTOCOL_HTTPS
	}

	return adminv1.ListenerProtocol_LISTENER_PROTOCOL_UNSPECIFIED
}

func listenerTLSFromProto(config *adminv1.ListenerTLSConfig) *gatewayv1alpha1.ListenerTLSConfig {
	if config == nil {
		return nil
	}

	result := &gatewayv1alpha1.ListenerTLSConfig{}
	for _, ref := range config.GetCertificateRefs() {
		result.CertificateRefs = append(result.CertificateRefs, gatewayv1alpha1.SecretObjectReference{Name: ref.GetName()})
	}

	return result
}

func listenerTLSToProto(config *gatewayv1alpha1.ListenerTLSConfig) *adminv1.ListenerTLSConfig {
	if config == nil {
		return nil
	}

	result := &adminv1.ListenerTLSConfig{}
	for _, ref := range config.CertificateRefs {
		result.CertificateRefs = append(result.CertificateRefs, &adminv1.SecretObjectReference{Name: ref.Name})
	}

	return result
}
