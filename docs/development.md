# 本地开发与单机运行

Ingate V2 原生支持 **Docker Compose 极简单机运行**与**本机源码直接调试**两种方式，不再依赖 Kubernetes、etcd 或 `kubectl`。

## 环境要求

- Go 1.27+（以 [go.mod](../go.mod) 为准）
- Node.js 24+ 与 npm 10+（仅修改 Web Console 时需要）
- Docker Engine 与 Docker Compose v2（用于启动 PostgreSQL / Envoy 或完整单机栈）
- `golangci-lint`、`buf`（执行 `make verify` / `make generate` 时需要）

## 方式一：极简单机 Docker Compose（4 容器）

默认仅需 4 个容器即可跑通完整控制面、Console、Envoy 与数据面（`postgres` + `control-plane` + `envoy` + `dataplane`）：

```sh
docker compose -f deploy/standalone/compose.yaml up --build
```

按需附加可选基础设施 Profile：

```sh
# 启用 ClickHouse 可观测明细与用量统计
docker compose -f deploy/standalone/compose.yaml --profile clickhouse up --build

# 启用 Redis（集群限流 / 会话映射 / 通知测试）
docker compose -f deploy/standalone/compose.yaml --profile ha up --build

# 启用 Kafka（高吞吐访问日志异步缓冲）
docker compose -f deploy/standalone/compose.yaml --profile kafka up --build
```

参考配置文件位于：

- [deploy/standalone/control-plane.yaml](../deploy/standalone/control-plane.yaml)
- [deploy/standalone/edge.yaml](../deploy/standalone/edge.yaml)
- [deploy/standalone/ai.yaml](../deploy/standalone/ai.yaml)
- [deploy/standalone/envoy.yaml](../deploy/standalone/envoy.yaml)

> 注意：单机开发配置在 `control-plane.yaml` 中显式设置了 `xds.allowInsecureAI: true` 以允许本地非 mTLS 订阅 `AISnapshot`；生产环境必须移除该选项并配置 `xds.certificateFile` / `xds.privateKeyFile` / `xds.clientCAFile` / `xds.clients` 启用 mTLS。

默认端口映射：

| 服务 | 本地端口 | 说明 |
| --- | --- | --- |
| Control Plane Admin API & Console | `127.0.0.1:8081` | 管理 API（`/api/admin/v1`）与内嵌静态控制台 |
| Control Plane Delta ADS xDS | `127.0.0.1:18000` | Envoy / Edge / AI 增量配置分发与双向心跳 |
| Envoy 数据面入口 | `127.0.0.1:8080` / `8443` | HTTP / HTTPS 流量入口 |

## 方式二：本机源码开发与调试

### 1. 构建两个二进制

```sh
make build
```

产物输出到 `bin/ingate-control-plane` 与 `bin/ingate-dataplane`。两个二进制均使用显式子命令（无隐式默认角色）：

```sh
# 仅启动 PostgreSQL
docker compose -f deploy/standalone/compose.yaml up -d postgres

# 执行数据库 Schema 迁移（configstore + opsstore）
./bin/ingate-control-plane migrate --config=./deploy/standalone/control-plane.yaml

# 启动一体化控制面（Admin API + xDS）
./bin/ingate-control-plane all --config=./deploy/standalone/control-plane.yaml

# 或 DB-less 只读 YAML 模式（无需 PostgreSQL，禁止 YAML 明文密钥）
./bin/ingate-control-plane xds --config-file=./path/to/declarative.yaml
```

首次启动控制面前可通过环境变量 `INGATE_INITIAL_ADMIN_PASSWORD` 指定初始 `admin` 密码（开发环境默认会初始化管理员账户）。

数据面支持单进程紧凑模式（`all`）或生产隔离双进程模式（`edge` / `ai`）：

```sh
./bin/ingate-dataplane all --edge-config=./deploy/standalone/edge.yaml --ai-config=./deploy/standalone/ai.yaml
```

### 2. 启动 Web Console 开发服务器

```sh
cd web/console
npm ci --ignore-scripts
npm run dev
```

Vite 开发服务器默认监听 `http://127.0.0.1:5173`，将 `/api/admin/v1` 代理至控制面（默认 `http://127.0.0.1:8081`，可通过 `INGATE_ADMIN_API_ORIGIN` 覆盖），并将 `/v1/(chat/completions|responses|messages)` 代理至本地 Envoy 入口用于在线调试。

## 验证与代码生成

```sh
# Go 格式化、go vet、golangci-lint、buf lint、单元测试与全量构建
make verify

# 含竞态检测的完整 Go 测试（含内存全链路端到端集成测试）
go test -race -count=1 ./...

# Web Console Prettier、Vitest、tsc 与 Vite 生产构建
make web-verify

# 修改 internal/pkg/rpc/proto/*.proto 后重新生成 Go 代码
make generate
```

生产 Kubernetes 数据面三容器安全基线（独立 UID 10001/10002/10003、共享 `fsGroup: 10000`、`readOnlyRootFilesystem` 与逆序优雅停机 `envoy -> ai -> edge`）见 [deploy/cluster/dataplane-pod-baseline.yaml](../deploy/cluster/dataplane-pod-baseline.yaml)。
