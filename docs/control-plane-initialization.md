# 控制面与 AI 数据面启动

本机逐进程开发的依赖、证书和启动命令见[开发运行说明](development.md)。
以下说明组件间的运行契约，不是完整的一键安装入口。

Controller 通过 Ingate API Server 的 List/Watch 读取领域资源，为 Envoy 和 AI Proxy 发布 Delta ADS。
派生配置不再写入 ConfigMap，因此不需要专有配置 Namespace，也不再有 `--ai-config-namespace` 参数。
业务 Namespace 仍由管理员通过 Ingate API 创建，Gateway、路由和后端引用仍在同空间解析。
原生 Namespace、ConfigMap API 继续保留，不因更换下发通道而删除 API 存储。

## 部署边界

Manager 使用指向 Ingate API 的 kubeconfig，不能误用宿主 Kubernetes 的当前上下文。
AI Proxy 只连接 Manager 的 ADS 地址，不再需要 kubeconfig 或读取 ConfigMap 的权限。
Manager 需要列出和监听 Gateway、HTTPRoute、Backend、AIBackend、ModelRoute、MCPBackend、MCPRoute、
Secret、Consumer 和 ConsumerKey，并需要更新 AIBackend 与 MCPBackend 的 status 子资源。
当前启动入口使用全 Namespace 缓存，部署身份须具备对应的集群范围读取权限。
Admin API 使用同一 Ingate API Server 的原生 Secret 客户端写入凭据，详情、列表及更新响应
使用元数据协商。部署身份需要业务 Namespace 内 Secret 的 create、get、list、patch、delete 权限。
元数据协商沿用 Secret 的原生资源授权，没有独立的权限类型。
Admin API 部署身份需要业务 Namespace 内 AIBackend 和 MCPBackend 的 create、get、update、delete 权限。
模型和工具发现还需要读取关联 Backend 与 Secret 的权限。调用方与密钥管理需要 consumers 和 consumerkeys 的
create、get、list、update、delete 权限。
Envoy 和 AI Proxy 可以是同一共享数据面组的多个副本；当前固定组名为 `ingate-shared-data-plane`。
每个实例的 Node ID 由部署侧分配，不能用 Node ID 代替身份认证。

ADS 支持显式启用 mTLS，按证书 DNS SAN 授权 Envoy 与 AI Proxy 订阅各自的资源。
省略安全配置时，开发通道使用明文 gRPC，只用于无敏感配置的受保护部署网络。
Unix 入口和出口目录必须由部署侧预先创建并限制权限。自动安装器仍待实现。
Backend 的上游 TLS 是另一段连接，已支持显式 SNI 与系统 CA。
Manager 未配置可用选主，只能部署一个副本；多个 Envoy/AI Proxy 副本不等于控制面支持多活。

## 启动接线

先准备 Ingate API 连接和 Manager 的 MySQL 配置。仓库配置只作示例，不包含可直接用于生产的连接凭据。

```sh
go run ./cmd/ingate-controller-manager \
  --kubeconfig /absolute/path/to/ingate.kubeconfig \
  --config /absolute/path/to/controller-manager.yaml \
  --xds-bind-address 127.0.0.1:18000 \
  --ai-ingress-socket /run/ingate/ingress.sock \
  --ai-egress-socket /run/ingate/egress.sock
```

Envoy 的 bootstrap 使用 `DELTA_GRPC` 连接同一 ADS 地址，`node.cluster` 使用上述组名。
AI Proxy 的[启动配置](../configs/ai-proxy.yaml)通过以下字段连接该服务：

```yaml
discovery:
  address: 127.0.0.1:18000
  node_id: ingate-ai-proxy-1
  max_response_bytes: 16777216
```

```sh
go run ./cmd/ingate-ai-proxy --conf configs/ai-proxy.yaml
```

地址中的回环只适用于同主机部署；跨主机需替换为受保护网络内可达的地址。
入口、出口 UDS 路径必须与 Envoy 和 Controller 的下发配置一致；它们是数据面主机路径，不是 Manager 本机连接路径。
示例接收预算是 16 MiB，须结合初始全集大小选择，不是默认值或无限容量。

## ADS mTLS

Controller 启动配置增加以下内容，与现有 mysql 配置放在同一文件。

```yaml
discovery_security:
  certificate_file: /etc/ingate/certs/controller.pem
  private_key_file: /etc/ingate/certs/controller-key.pem
  client_ca_file: /etc/ingate/certs/clients-ca.pem
  clients:
    envoy.ingate.internal: envoy
    ai-proxy.ingate.internal: ai-proxy
```

AI Proxy 在 discovery 下配置 TLS。证书应具有客户端用途，DNS SAN 与 Controller 授权名单相符。

```yaml
discovery:
  address: controller.internal:18000
  node_id: ingate-ai-proxy-1
  max_response_bytes: 16777216
  tls:
    ca_file: /etc/ingate/certs/controller-ca.pem
    server_name: controller.ingate.internal
    certificate_file: /etc/ingate/certs/ai-proxy.pem
    private_key_file: /etc/ingate/certs/ai-proxy-key.pem
```

Envoy 在现有 ADS Cluster 下增加原生 transport_socket 配置。保留已有的 HTTP/2、地址与端口设置。

```yaml
transport_socket:
  name: envoy.transport_sockets.tls
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.UpstreamTlsContext
    sni: controller.ingate.internal
    common_tls_context:
      alpn_protocols: [h2]
      tls_params:
        tls_minimum_protocol_version: TLSv1_2
      tls_certificates:
        - certificate_chain:
            filename: /etc/ingate/certs/envoy.pem
          private_key:
            filename: /etc/ingate/certs/envoy-key.pem
      validation_context:
        trusted_ca:
          filename: /etc/ingate/certs/controller-ca.pem
        match_typed_subject_alt_names:
          - san_type: DNS
            matcher:
              exact: controller.ingate.internal
```

TLS 和证书用途检查由 Go/gRPC 或 Envoy 提供，最低 TLS 版本为 1.2。
ADS 服务端证书和 Client CA 在每次新握手时重读。Controller 的授权名单及数据面客户端证书在启动时加载。路由配置经 Delta ADS 同步。
Node ID 只用于实例标识，Node cluster 仍使用固定共享组名。授权同时检查后续订阅与 ACK/NACK，
流内切换类型或数据面组越权时返回 PermissionDenied。
AIBackend 和 MCPBackend 使用内联 securityPolicy 引用凭据。Manager 将密钥编译为独立 Authentication 资源，
AI Proxy 在模型和 MCP 请求中按配置注入凭据。未启用 mTLS 时发布器过滤凭据，依赖凭据的请求返回不可用。

## 同步与就绪

Manager 等待所需资源的源集合同步后发布第一份有效配置。没有 AI 路由时发布合法空集合。
AIBackend 与 MCPBackend 的 ResolvedRefs Condition 记录当前 generation 的网络后端与凭据解析结果。
密钥更新通过独立认证资源的 Delta 生效。
AI Proxy 在完整批次校验、构建入口索引后交换运行视图并 ACK；首次成功之前，请求返回配置不可用。
完整撤销路由后仍有有效空视图，请求返回未匹配；断线或坏更新保留最近有效值，不解释为资源删除。
进程重启不继承内存版本，会重新完整同步；普通重连通过已接受版本补发变化和删除。

HTTP 关闭时先停止接收并排空在途请求，再取消 ADS Loader，最后关闭连接。
已捕获视图不会在处理中改变。Manager ready 仅说明本地监听和缓存状态，不表示代理已 ACK 或真实后端可用。
早期独立策略方案的跨进程与 mTLS 验证记录见 [ADR 0018](decisions/0018-upstream-api-key.md)。
当前上游服务与内联认证契约见[统一上游服务抽象与上游认证设计](design/upstream-service-and-authentication.md)。
