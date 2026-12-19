# Ingate

Ingate 是面向独立产品交付（同时支持**极简单机部署**与**多节点高可用集群**）的一体化 **AI + API + MCP + API 安全网关**。

系统由**两个对称的 Go 二进制**（`ingate-control-plane`、`ingate-dataplane`）、**官方标准无魔改 Envoy** 与 **React/TypeScript 静态 Web 控制台**组成，全仓零 Kubernetes / etcd 依赖。

## 架构概览

```mermaid
flowchart LR
    Console[Web Console] -->|Admin API| CP[ingate-control-plane<br/>all / api / xds / analyzer / migrate]
    CP <--> PG[(PostgreSQL<br/>configstore + opsstore)]
    CP -.->|只读查询| CH[(ClickHouse)]

    CP <==>|Delta ADS + 心跳| Envoy[Official Envoy]
    CP <==>|EdgeSnapshot + 心跳| Edge[ingate-dataplane edge]
    CP <==>|AISnapshot| AI[ingate-dataplane ai]

    Client[Client] --> Envoy
    Envoy -->|RoutePolicyIR 直通| Backend[HTTP Backends]
    Envoy <-->|ext_proc: edge-sync.sock| Edge
    Envoy -->|ALS: edge-als.sock| Edge
    Envoy -->|AI & MCP: ai.sock| AI
    AI -->|H2C: egress.sock / 可选受管直连池| Envoy
    AI -->|UDS gRPC: policy & logs| Edge
```

更多模块边界、安全模型与 `depguard` 规则见 [ARCHITECTURE.md](ARCHITECTURE.md) 与 [docs/design/product-architecture-v2.md](docs/design/product-architecture-v2.md)。

## 二进制与显式子命令

两个二进制均采用**显式子命令（无隐式默认角色）**，避免生产配置失误：

| 二进制 | 子命令 | 说明 |
| --- | --- | --- |
| `ingate-control-plane` | `all` | 单机一体化运行 Admin API + 静态 Console + xDS 控制面 |
| `ingate-control-plane` | `api` | 仅运行 Admin API 与可选静态 Console |
| `ingate-control-plane` | `xds` | 仅运行 Reconciler、Delta ADS xDS（支持 `instance_group` 灰度）与心跳服务 |
| `ingate-control-plane` | `analyzer` | 运行有界内存（5 万槽位 LRU）API 资产聚类与业务账号画像分析器 |
| `ingate-control-plane` | `migrate` | 执行 `configstore` 与 `opsstore` PostgreSQL Schema 迁移 |
| `ingate-dataplane` | `all` | 单机/紧凑模式同进程运行 `edge` 与 `ai`（跨角色仍经本机 UDS gRPC 通信） |
| `ingate-dataplane` | `edge` | 生产边缘容器：`ext_proc`（账号识别/登录采样/内置插件）、两阶段限流与 FinOps 预算、ALS WAL、私网探测 |
| `ingate-dataplane` | `ai` | 生产 AI/MCP 推理容器（零 DB/Redis/Kafka 驱动）：OpenAI/Anthropic SSE 互转、MCP 聚合、可选受管提供商直连池 |

支持 `--config-file` 进入控制面只读 DB-less YAML 声明式运行模式（严禁 YAML 存明文密钥，强制使用 `env://` 或 `file://` 引用）。

## 核心能力

- **AI 网关**：OpenAI `/v1/chat/completions`、`/v1/responses`、`/v1/models` 与 Anthropic `/v1/messages` 协议转换、零拷贝 SSE 用量提取、优先级分流与故障自动降级、两阶段 Token 预扣与断连强结算（`context.WithoutCancel`）。
- **MCP 网关**：多 MCP 后端按 `toolPrefix` 聚合、按 Consumer 授予细粒度工具白名单与请求限流、经边缘节点安全探测工具列表。
- **API 网关与插件**：基于 `RoutePolicyIR` 两档编译（无策略路由零 `ext_proc` 绕过；策略路由单跳 `ext_proc`）；统一 `PluginBinding` 支持官方内置签名 `ext_proc` 插件与第三方 Envoy Wasm 沙箱插件。
- **API 资产与账号安全闭环**：异步 5 万槽位 LRU 路径归一化聚类、疑似登录接口发现与规则草案生成、登录路由定向 `ModeOverride` 采样绑定不透明会话（`session.Store` 15ms 硬超时 + 本地只读热缓存 + 64KB 防 Zip Bomb）、业务账号画像、封禁与按账号限流。
- **FinOps 模型计费与月度预算**：多租户 `ModelPricing` 定点微美元计价、`BudgetPolicy` 月度支出账本告警阈值与超额硬阻断。
- **单机到集群无缝演进**：4 条存储接缝（`notifier`、`ratelimit`、`session`、`accesslog`）均提供零依赖单机实现与生产级分布式实现（PostgreSQL / Redis / ClickHouse / Kafka），支持多 `instance_group` 灰度与 KMS/Vault KEK 热轮换。

## 构建与检查

需要 `go.mod` 指定的 Go 工具链与 Node.js 24：

```sh
make build            # 构建 bin/ingate-control-plane 与 bin/ingate-dataplane
make verify           # 格式检查 + go vet + golangci-lint + buf lint + go test + build
make web-verify       # 控制台 Prettier + Vitest + tsc + vite build
make generate-proto   # 修改内部 proto 后重新生成 Go 代码
```

## 快速部署

- **极简单机 Docker Compose**（默认 4 容器：PostgreSQL + Control Plane + Envoy + Data Plane，按需附加 `--profile clickhouse` / `ha` / `kafka`）：

```sh
docker compose -f deploy/standalone/compose.yaml up --build
```

- **Kubernetes 集群数据面 Pod 安全基线**：见 [deploy/cluster/dataplane-pod-baseline.yaml](deploy/cluster/dataplane-pod-baseline.yaml)。
- **参考配置文件**：见 [deploy/standalone/control-plane.yaml](deploy/standalone/control-plane.yaml)、[deploy/standalone/edge.yaml](deploy/standalone/edge.yaml)、[deploy/standalone/ai.yaml](deploy/standalone/ai.yaml)。
