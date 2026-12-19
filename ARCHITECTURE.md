# Architecture

Ingate V2 is a unified **AI + API + MCP + API Security Gateway** designed for both minimal standalone deployments and high-availability multi-node clusters. It consists of **two symmetrical Go binaries** (`ingate-control-plane` and `ingate-dataplane`), official unmodified **Envoy**, and the static **Web Console**.

```mermaid
flowchart LR
    Console[Web Console] -->|HTTP Cookie+CSRF / Bearer| CP[ingate-control-plane<br/>all / api / xds / analyzer / migrate]
    CP <--> PG_CFG[(PostgreSQL configstore)]
    CP <--> PG_OPS[(PostgreSQL opsstore)]
    CP -->|Read-only| CH[(ClickHouse obsstore)]

    CP <==>|Delta ADS + Heartbeat| Envoy[Official Envoy]
    CP <==>|EdgeSnapshot + Heartbeat| Edge[ingate-dataplane edge]
    CP <==>|AISnapshot| AI[ingate-dataplane ai]

    Client[Clients] --> Envoy
    Envoy -->|RoutePolicyIR Tier 1 passthrough| Backend[HTTP Backends]
    Envoy <-->|Tier 2 ext_proc: edge-sync.sock| Edge
    Envoy -->|Public ALS: edge-als.sock| Edge
    Envoy -->|AI & MCP: ai.sock| AI
    AI -->|H2C: egress.sock / ALS disabled| Envoy
    AI -->|UDS gRPC bridge: policy & logs| Edge

    Edge <--> RL[ratelimit: memory / Redis]
    Edge <--> Sess[session: memory / Redis + hot cache]
    Edge -->|WriteBatch + WAL| Sink[accesslog: stdout / ClickHouse / Kafka]
    CP -->|analyzer: 50k LRU| PG_OPS
```

## Binaries and Explicit Subcommands

Both Go binaries use explicit subcommands (no implicit default role) to prevent accidental misconfiguration in production:

- **`cmd/ingate-control-plane`**: `all` | `api` | `xds` | `analyzer` | `migrate` (supports `--config-file` DB-less read-only YAML mode).
- **`cmd/ingate-dataplane`**: `all` (standalone/compact single process) | `edge` (production edge container) | `ai` (production AI/MCP container). Even under `all`, `edge` and `ai` communicate exclusively over local UDS gRPC.

## Dependency Boundaries (`depguard`)

`.golangci.yml` enforces strict compile-time boundaries across the repository:

1. **Zero Kubernetes / etcd dependencies** repo-wide (`k8s.io/**`, `sigs.k8s.io/**`, `go.etcd.io/**` forbidden).
2. **`internal/dataplane/edge/**` ↔ `internal/dataplane/ai/**`** are mutually forbidden; cross-role traffic only crosses `internal/pkg/rpc/gen/**`.
3. **`internal/dataplane/ai/**`** cannot import `internal/pkg/db/**`, `internal/pkg/redis`, `internal/pkg/ratelimit`, `internal/pkg/session`, `internal/pkg/accesslog/{stdout,clickhouse,kafka}`, or any storage driver.
4. **`internal/dataplane/edge/**`** cannot import PostgreSQL (`internal/pkg/db/postgres`, `pgx`).
5. **Control plane role isolation**: `internal/controlplane/{admin,xds,analyzer}` are mutually forbidden; inside `xds/`, `compiler` is a pure snapshot compiler (zero gRPC/notifier/server), while `reconciler` and `server` depend only on `compiler` (mutually forbidden); `xds` cannot import `opsstore`, `obsstore`, or SQL drivers; `analyzer` cannot import `store/*`; `admin/server/**` cannot import `store/*` or storage drivers; `admin/service/**` cannot import `admin/server`, `admin/api`, or Gin.
6. **Leaf packages** (`internal/pkg/gateway`, `internal/controlplane/resource`, `internal/controlplane/admin/api`) have zero Web framework or database driver dependencies.
7. **Seam implementations (`composition-root-only`)**: top-level seam packages (`internal/pkg/{notifier,ratelimit,session,accesslog}`) expose pure contracts only; concrete driver subpackages (`memory`, `stdout`, `redis`, `clickhouse`, `kafka`) are restricted to `app.go` composition roots (and tests).

## Package Map

| Path | Contents |
| --- | --- |
| `cmd/ingate-control-plane/` | Control plane CLI (`all`, `api`, `xds`, `analyzer`, `migrate`). |
| `cmd/ingate-dataplane/` | Data plane CLI (`all`, `edge`, `ai`). |
| `internal/controlplane/` | Composition root (`app.go`, `config.go`, `{admin,xds,analyzer}.go`), shared `resource` (pure declarative models) & `store/{configstore,opsstore,obsstore}`, and 3 isolated role domains: `admin/{api,service,server/{middleware,handler}}`, `xds/{compiler,reconciler,server}` (pure compiler, level-triggered reconciler + DB-less YAML source, multi-`instance_group` Delta ADS + heartbeat gRPC server), `analyzer` (50k-slot LRU API/account clustering). |
| `internal/dataplane/` | `snapshot` (Delta ADS client + optional KEK-encrypted cache), `edge/{policy (FinOps budget + ratelimit),extproc (account recognition + login sampling + built-in plugins),als,discovery}`, `ai/{model,mcp,egress (egress.sock + opt-in direct pool),bridge}`. |
| `internal/pkg/` | Thin cross-plane `gateway` contract, 4 pure-contract storage seams (`notifier`, `ratelimit`, `session`, `accesslog`) with flat driver subpackages, `crypto` (AES-256-GCM + `KeySetReloader`), `db/{postgres,clickhouse}`, `redis`, `errorsx`, `ginx`, `rpc/{proto,gen}`, `serve`, `log`, `tlscert`, `version`. |
| `deploy/` | `standalone/` (4-container Docker Compose + optional `clickhouse`/`ha`/`kafka` profiles + sample YAMLs + Envoy bootstrap) and `cluster/` (3-container Pod security baseline). |
| `web/console/src/` | React + TypeScript management console. |
