# 0015：AI Proxy 应用分层与能力包布局

- 状态：已接受，当前布局已实现。
- 日期：2026-10-15；2026-12-11 收敛为垂直协议内聚布局，移除不必要的中间胶水层。

## 背景与决定

AI Proxy 是独立的数据面代理组件。它不是 CRUD 管理系统，不需要为了凑齐经典 Web 分层而强拆 `server`/`handler`/`service`/`protocol`/`errno`/`pkg` 六层胶水包；否则一次请求要在多个包之间来回解包 `RequestParams`、借 `context.Context` 传递可变日志结构。

因此采用按协议与数据面职责垂直内聚的 4 子包布局：

```text
internal/
├── aiproxy/
│   ├── app.go               # Run、依赖装配与退出顺序
│   ├── config.go            # 启动 YAML 读取与校验
│   ├── server.go            # UDS HTTP 协议分流（model / mcp）与 Envoy 出口连接池
│   ├── accesslog.go         # 模型与 MCP 访问日志异步批量上报（ALS）
│   ├── conf/                # protobuf 启动契约及生成代码
│   ├── xds/                 # Delta ADS 客户端与不可变运行态快照（Snapshot）
│   │   ├── client.go        # mTLS 建连（握手热加载证书）、Delta ADS 订阅重连与增量应用
│   │   ├── snapshot.go      # 不可变快照构建与只读查询（模型、MCP、调用方密钥与授权）
│   │   └── xdstest/         # 跨包测试使用的内存 ADS 资源源
│   ├── model/               # 垂直内聚的大模型代理
│   │   ├── proxy.go         # HTTP 入口、鉴权选路、流式转发、OpenAI 错误响应与模型日志
│   │   ├── openai.go        # OpenAI 请求校验、模型改写、模型列表与错误编码
│   │   └── usage.go         # 非流式 JSON 与 SSE 流式 Token 用量提取
│   └── mcp/                 # 垂直内聚的 MCP 代理
│       ├── proxy.go         # HTTP 入口、同源校验、请求分派、JSON-RPC 错误与 MCP 日志
│       ├── catalog.go       # 上游 tools/list 并发分页抓取与聚合（MCP Go SDK）
│       ├── forward.go       # tools/call 零拷贝流式转发与 Header 清洗
│       └── protocol.go      # MCP 2026-07-28 信封/镜像头校验与工具名改写
├── pkg/aidataplane/         # 控制面中间表示、可信入口解析、目标绑定与校验
└── pkg/accesslog/           # 公网请求标识解析与日志事件契约
api/aidataplane/v1/          # Controller 与 Proxy 共享的 protobuf 分发契约
```

`xds` 的 `Client` 和 `Snapshot` 放在同一个包，因为它们共同拥有配置构建与只读交接的不变量。
启动 `conf` 与动态快照不是一回事：前者启动时读取，后者由 Delta ADS 更新。
`xds/xdstest` 只供测试组装，生产调用链不导入它。

## 调用方向

```text
aiproxy.newHTTPServer（按 EntryProtocolHeader 分流）
  ├─ model.Proxy
  │    ├─ xds.Client.Snapshot() → Snapshot.ResolveModel / ListModels
  │    ├─ openai 校验、模型改写、用量提取
  │    └─ 原生 http.Client → Envoy UDS
  └─ mcp.Proxy
       ├─ xds.Client.Snapshot() → Snapshot.ResolveMCP
       ├─ protocol 校验、同源校验、catalog 并发聚合、forward 清洗转发
       └─ 原生 http.Client → Envoy UDS
```

`model` 与 `mcp` 互不依赖，也不反向依赖 `aiproxy` 根包；访问日志上报通过各自消费侧的最小 `AccessLogReporter` 接口注入。
Controller 依赖共享编译表示和分发协议，不导入 AI Proxy 的 `xds` 或协议包。

## 生命周期与错误

组合根构造原生 Envoy UDS `http.Client`、`xds.Client`、`model.Proxy`、`mcp.Proxy` 和 Kratos HTTP Server。
`Run` 拥有日志、发现连接、ALS 上报端与入口监听器，Kratos 拥有 HTTP 生命周期。
HTTP 有界排空后取消并等待 `xds.Client`，再关闭出站连接池、ALS 上报端与发现连接。
ADS 客户端在每次 TLS 握手时重新读取客户端证书和私钥。

`model` 与 `mcp` 内部业务路径全部返回标准 Go `error`，由各自顶层 `ServeHTTP` 单点写回协议错误并记录日志：
- 模型错误使用 OpenAI error envelope；
- MCP 使用 JSON-RPC 2.0；
- 上游响应不经过本地错误编码，流开始后失败通过 `http.ErrAbortHandler` 中断并记录 `interrupted=true`，绝不在已开始的响应后追加 JSON。

## 采用理由与边界

相比早期 6 层横切结构，垂直内聚让每条协议链路从入站校验、快照查询、上游转发到访问日志全部收在同一个包内，去掉了中间 DTO 拷贝、Context 可变状态传递和跨包错误码映射。
新增模型提供商协议时，按实际 schema 和转换需求在 `model/` 下增加对应协议文件或子包，不预建空注册表或抽象插件框架。
详见[运行契约](../design/ai-model-operations-and-deployment.md)、[编译资源契约](../design/ai-compiled-config-contract.md)和[增量设计](../design/control-plane-incremental-design.md)。
这些决定不代表真实 Envoy 或生产部署已经验收。
