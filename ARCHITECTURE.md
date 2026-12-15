# Architecture

Ingate manages gateway configuration through a control plane and serves traffic through Envoy with small Go data-plane services. The Admin API writes desired resources to the Ingate API Server. The Controller watches those resources, builds runtime configuration, publishes it over Delta ADS, and maintains the PostgreSQL query projection. The Console calls the Admin API; it does not access storage directly.

```mermaid
flowchart LR
    Console[Web Console] -->|HTTP| Admin[ingate-admin-api]
    Admin -->|resource writes| API[ingate-apiserver]
    API --> etcd[(etcd)]
    API -->|List / Watch| Controller[ingate-controller-manager]
    Controller -->|Delta ADS| Envoy[Envoy]
    Controller -->|Delta ADS| Proxy[ingate-ai-proxy]
    Controller -->|query projection| PG[(PostgreSQL)]
    Admin -->|resource queries| PG
    Admin -->|access-log queries| CH[(ClickHouse)]

    Client[Clients] --> Envoy
    Envoy -->|HTTP routes| Backend[HTTP backends]
    Envoy -->|rate limit via UDS| Policy[ingate-policy]
    Policy --> Redis
    Envoy -->|model and MCP via UDS| Proxy
    Proxy -->|egress via UDS| Envoy
    Proxy -->|access and usage events via UDS| ALS[ingate-als]
    Envoy -->|access events via UDS| ALS
    ALS -->|async events| Kafka[(Kafka)]
    ALS <--> Disk[Local queue]
    Kafka --> Sink[ingate-sink-worker]
    Sink --> Redis[(Redis)]
    Sink --> CH
```

The seven Go components are `ingate-apiserver`, `ingate-controller-manager`, `ingate-admin-api`, `ingate-ai-proxy`, `ingate-policy`, `ingate-als`, and `ingate-sink-worker`. Envoy handles network routing and egress; the Console is the browser UI. Ordinary HTTP routes go through Envoy to their backend. Model and MCP requests use the AI Proxy for protocol handling. Access events flow through ALS and Kafka to the sink worker; the Admin API reads the PostgreSQL resource projection and ClickHouse observability data.

## Dependency boundaries

`.golangci.yml` uses `depguard` to keep component packages from importing one another's `internal` implementations. Components may use their own package tree and shared code under `internal/pkg/`. Within Admin API, dependencies flow strictly downward (`server → middleware / handler → service → store / discovery`, with leaf packages `api`, `types`, and `errno`): `api` defines the explicit HTTP Request/Response DTO contracts (embedding `v1alpha1` resource specs directly, with zero framework or storage dependencies); `types` holds pure internal domain structs and query parameters with zero third-party or HTTP tag dependencies; `errno` defines Admin API-specific business error codes (auth, CSRF, observability, upstream discovery) built on `internal/pkg/errorsx`; `store` owns internal storage sentinel errors (`ErrNotFound`, `ErrConflict`, etc.) without importing `errno`; `server` owns Gin HTTP engine assembly and route groups; `middleware` owns Admin API cross-cutting middleware (stdlib CSRF protection, Bearer/Cookie session auth, and namespace guard); `handler` owns modular Gin HTTP handlers (`RegisterRoutes`, typed `ginx/core` generic helpers returning explicit `api.*Response` structs without `gin.H`) without touching `store` or `discovery`; `service` holds all business rules without Gin, `api` DTOs, or database drivers; `store` encapsulates API Server, PostgreSQL, Redis, and ClickHouse persistence; and `discovery` isolates stateless outbound HTTP/OpenAI/MCP discovery. Shared HTTP error primitives live in `internal/pkg/errorsx/`, and shared Gin helpers are split into `internal/pkg/ginx/core/` (`HandleJSONRequest`, `HandleQueryRequest`, `HandleUriRequest`, `HandleEmptyJSONRequest`, `WriteResponse`) and `internal/pkg/ginx/middleware/` (`Logger`, `Recovery`, `Timeout`, `MaxBodySize`, `RequireJSON`). Kubernetes API dependencies belong to the API Server and Controller Manager. The four data-plane binaries (`ingate-ai-proxy`, `ingate-policy`, `ingate-als`, and `ingate-sink-worker`) do not depend on `k8s.io/*` at runtime.

## Package map

| Path | Contents |
| --- | --- |
| `cmd/` | One executable entry point per Go component. |
| `pkg/apis/gateway/` | Public gateway resource types, versions, and generated Kubernetes support code. |
| `internal/<component>/` | Component-owned startup, handlers, services, storage adapters, and runtime logic. |
| `internal/pkg/` | Shared infrastructure such as API Server client (`apiclient`), PostgreSQL, sqlc `db` migrations & queries, Redis, ClickHouse, Kafka, shared HTTP/gRPC server lifecycle (`server`), structured HTTP/gRPC errors (`errorsx`), Gin core & middleware (`ginx/{core,middleware}`), access-log, internal RPC protobuf contracts (`internal/pkg/rpc/{proto,gen}`), and data-plane contracts. |
| `web/console/src/` | React application, API client, domain types and helpers, and feature modules. |

## How to extend

| Change | Main files and steps |
| --- | --- |
| Add a field to an existing route or backend | Update the matching type in `pkg/apis/gateway/v1alpha1/{httproute,modelroute,mcproute,backend,aibackend,mcpbackend}.go`; update the corresponding Controller path in `internal/controllermanager/controller/gateway/{httproute,modelroute,mcproute,backends,ai_resource_translation}.go` and, for editable fields, `web/console/src/domain/resourceTypes.ts` plus the relevant feature form. Regenerate Kubernetes outputs with `make generate-kubernetes`. Admin API handlers embed `v1alpha1` specs directly and service/store use generic CRUD, so no duplicate resource structs are needed. |
| Add a gateway resource | Add the API type under `pkg/apis/gateway/v1alpha1/`; register API Server storage in `internal/apiserver/registry/gateway/storage.go` and `resources.go`; register its watch/projection in `internal/controllermanager/controller/gateway/source.go` and add typed compilation where needed; add the typed store and projection mapping in `internal/adminapi/store/`, wire it in `store.NewSet` and `service.NewSet` with a `service.Resource` constant, and add/register its Gin handler in `internal/adminapi/handler/`; add the Console API and feature module. Regenerate Kubernetes code. |
| Add an AI model protocol | Add a provider file or package under `internal/aiproxy/model/` (alongside `openai.go` and `usage.go`), following the request/response and streaming boundaries in `internal/aiproxy/model/proxy.go`; wire it to `model.Proxy` and add protocol-focused coverage. |
| Add a Console feature | Add the module under `web/console/src/features/<domain>/`, using one of `auth/`, `resources/`, `forms/`, `detail/`, `security/`, or `observability/`; keep API adapters in `src/api/` and domain types/behavior in `src/domain/`. |
