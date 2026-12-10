# 控制面增量编译与配置分发

Gateway Controller 把同一份声明编译成 Envoy 路由和 AI Proxy 规则。controller-runtime 接收资源事件，分层 IR 状态表（`dataplane/ir.Map`）识别命名 IR 的键值变化，go-control-plane 依据资源版本发送 Delta ADS 响应。

~~~mermaid
flowchart LR
    K8s["controller-runtime Cache"]
    K8s --> T["拓扑与后端事件"]
    K8s --> C["Consumer 与 ConsumerKey 事件"]
    T --> S["拓扑快照与引用裁决"]
    T --> B["后端内容更新"]
    S --> E["Envoy IR"]
    S --> A["AI IR"]
    B --> E
    C --> A
    E --> SC["Envoy SnapshotCache"]
    A --> LC["AI Proxy LinearCache"]
    SC --> ED["Envoy Delta ADS"]
    LC --> AD["AI Proxy Delta ADS"]
~~~

## 1. 事件来源与快照

Controller 使用 Manager 缓存中的 Gateway、HTTPRoute、ModelRoute、MCPRoute、Backend、AIBackend、MCPBackend、Secret、Consumer 和 ConsumerKey。启动时等待各监听处理器回放缓存中的对象。队列随后处理一次初始拓扑和一次初始密钥协调，空对象集也有首份配置。

Informer 处理器在同一把锁下登记只读投影。拓扑协调持锁复制本轮用到的索引，再释放锁执行计算。路由、后端、证书、凭据和状态依据同一份已观察的输入。来自不同 Kind 的 Kubernetes 事件可以先后到达，后续事件继续驱动协调。

| 事件 | 队列键 | 影响 |
| --- | --- | --- |
| Gateway、路由、协议后端或 Secret 变化 | 共享拓扑键 | 重算接纳、同空间引用与期望配置 |
| Backend 创建、开始删除或删除 | 共享拓扑键 | 更新引用是否可用 |
| 活跃 Backend 的 IP、DNS、端口、权重或 TLS 变化 | Backend 的 Namespace 和名称 | 替换已被引用的网络 Cluster IR |
| Consumer 或 ConsumerKey 变化 | 调用方密钥键 | 核对 Owner UID 和可用密钥，更新 AI ConsumerKey IR |

投影丢弃展示名和前次 Status 等运行无关字段。需要回写状态的对象保留 UID 和 generation。回写时核对对象身份、代次及现有 Conditions，并沿用 API Server 的 resourceVersion 并发控制。最近的证书生效或到期时间由拓扑协调通过 `RequeueAfter` 返回。

## 2. IR 与配置发布

拓扑编译按稳定顺序裁决端口与主机名冲突，解析同空间的父引用和后端。失效引用保留应被匹配的拒绝规则。HTTPS 仅发布通过主机名验证且处于证书链共同有效期内的证书。

Envoy IR 以 LDS、RDS、共享后端 Cluster 和 SDS 的各自身份存储。明文入口使用端口级 RDS，HTTPS 使用精确主机的 RDS。路由编译接收入口协议与 TLS 元数据，按模型接口和 MCP 精确路径构建公网路由。AI 专用出口和普通 HTTP 可指向同一个 Backend Cluster。直连 IP 的单个 Cluster IR 产生 CDS 与 EDS。DNS 后端将端点内嵌到 CDS。

AI IR 以 Entry、ModelRule、ModelRouteAuthorization、MCPRoute、Authentication 和 ConsumerKey 的名称存储。明文开发通道只发布公开资源。依赖缺失凭据的目标在 AI Proxy 一侧拒绝。Envoy 证书发现要求启用 ADS mTLS。

每次 IR 写入先基于当前快照计算键值差异，再仅编译发生变化的键；仅当发布安装成功后才提交新 IR 状态。Envoy 复用上一份原生快照中的 protobuf 和版本，对变化的资源使用 go-control-plane 的确定性编码和哈希。AI Proxy 的变更一次交给 LinearCache，由原生缓存负责资源版本和 Delta 响应。删除使用同一批次撤销旧键。

通常 HTTP 和 AI 对 Envoy 的期望在同一份快照安装。构建失败时可独立尝试两路 Envoy 输出，保留出错一侧之前的有效配置。AI Proxy 有独立的发布结果。缓存安装后的通知失败交由工作队列重试，已安装版本仍可供重新订阅读取。

Controller Manager 的 `--envoy-system-ca-bundle` 默认使用 Envoy 主机或容器内的
`/etc/ssl/certs/ca-certificates.crt`。RLS 的 `--policy-rls-connect-timeout`、
`--policy-rls-fail-open-timeout` 和 `--policy-rls-fail-closed-timeout` 默认分别为
1 秒、50 毫秒和 100 毫秒。

## 3. 后端就地更新与传播边界

模型出口目标名绑定模型协议参数和 Backend 身份。MCP 出口目标名绑定 Backend 身份。后端地址、端口、权重与 TLS 可以在相同 Cluster 名下更新。纯 IP 端点编辑只改变 EDS 版本，TLS 编辑改变 CDS 版本，IP 与 DNS 形态切换可能同时改变 CDS、EDS。

例如，模型流量与普通 HTTP 都引用 `team-a/model-network`，把 IP 从 `192.0.2.1` 换成 `192.0.2.2` 时，Envoy 保留路由、目标 Header 和 Cluster 名，只接收新的端点分配。已捕获旧规则但稍后到达 Envoy 的请求，也会按 Envoy 当时生效的 Cluster 转发。修改模型协议参数或重新绑定 Backend 会改变模型出口目标名。

缓存安装、Delta 响应、客户端 ACK 和真实转发分别确认不同阶段。Envoy 和 AI Proxy 独立订阅。更新、撤销与证书切换存在传播窗口。ADS 服务端证书和 Client CA 在新握手时重读，活动连接使用握手时建立的身份。

## 4. 成本与检查

拓扑事件仍读取完整投影，执行冲突和引用裁决，并比较期望 IR。订阅和 SnapshotCache 也需要完整的当前视图。后端和密钥事件跳过拓扑编译，未变 IR 跳过转换，Delta ADS 发送驻留客户端需要的变化。

| 检查 | 代码 |
| --- | --- |
| Informer 初始回放、Backend 内容与 ConsumerKey 队列范围 | [Gateway Source 测试](../../internal/controllermanager/controller/gateway/collections_test.go) |
| Backend IP 与 TLS 分别更新 EDS 和 CDS，LDS/RDS 复用原资源 | [Envoy Snapshot 测试](../../internal/controllermanager/dataplane/envoy/snapshot_test.go) |
| ConsumerKey 轮转的 Delta ADS 响应与未重复执行的拓扑发布 | [AI Publication 测试](../../internal/controllermanager/controller/gateway/ai_publication_test.go) |
| HTTPS 时间边界、缺失引用与 Gateway 冲突裁决 | [Gateway 拓扑测试](../../internal/controllermanager/controller/gateway/entry_graph_test.go) |
