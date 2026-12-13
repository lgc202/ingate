# Architecture

Ingate manages gateway configuration through a control plane and serves traffic through Envoy with small Go data-plane services. The Admin API writes desired resources to the Ingate API Server. The Controller watches those resources, builds runtime configuration, publishes it over Delta ADS, and maintains the PostgreSQL query projection. The Console calls the Admin API; it does not access storage directly.

```mermaid
flowchart LR
    Console[Web Console] -->|HTTP / gRPC| Admin[ingate-admin-api]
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

`.golangci.yml` uses `depguard` to keep component packages from importing one another's `internal` implementations. Components may use their own package tree and shared code under `internal/pkg/`. Within Admin API, dependencies flow strictly downward (`server → handler → service → store / discovery`, sharing leaf packages `types` and `errno`): `types` holds pure shared data structs and query parameters with zero third-party imports; `errno` centralizes sentinel errors, public error codes, and mapping; `server` owns Kratos HTTP/gRPC setup, middleware, codec, and browser session handling; `handler` owns thin protobuf adapters registered via `handler.Register` without touching `store` or `discovery`; `service` holds all business rules without Kratos, protobuf, or database drivers; `store` encapsulates API Server, PostgreSQL, Redis, and ClickHouse persistence; and `discovery` isolates stateless outbound HTTP/OpenAI/MCP discovery. Kubernetes API dependencies belong to the API Server and Controller Manager. The four data-plane binaries (`ingate-ai-proxy`, `ingate-policy`, `ingate-als`, and `ingate-sink-worker`) do not depend on `k8s.io/*` at runtime.

## Package map

| Path | Contents |
| --- | --- |
| `api/` | Protobuf service and event contracts plus generated Go/gRPC/HTTP code. |
| `cmd/` | One executable entry point per Go component. |
| `pkg/apis/gateway/` | Public gateway resource types, versions, and generated Kubernetes support code. |
| `internal/<component>/` | Component-owned startup, handlers, services, storage adapters, and runtime logic. |
| `internal/pkg/` | Shared infrastructure such as PostgreSQL, sqlc `db` migrations & queries, Redis, ClickHouse, Kafka, access-log, and data-plane contracts. |
| `web/console/src/` | React application, API client and generated ProtoJSON declarations, domain helpers, and feature modules. |

## How to extend

| Change | Main files and steps |
| --- | --- |
| Add a field to an existing route or backend | Update the matching type in `pkg/apis/gateway/v1alpha1/{httproute,modelroute,mcproute,backend,aibackend,mcpbackend}.go` and wire contract in `api/admin/v1/{httproute,modelroute,mcproute,backend,aibackend,mcpbackend}.proto`; update the corresponding Controller path in `internal/controllermanager/controller/gateway/{httproute,modelroute,mcproute,backends,ai_resource_translation}.go` and, for editable fields, `web/console/src/domain/resources.ts` plus the relevant feature form. Regenerate Kubernetes or protobuf outputs with the repository Make targets. Admin API service and repository use generic resource CRUD and need no duplicate resource structs. |
| Add a gateway resource | Add the API type and protobuf contract under `pkg/apis/gateway/v1alpha1/` and `api/admin/v1/`; register API Server storage in `internal/apiserver/registry/gateway/storage.go` and `resources.go`; register its watch/projection in `internal/controllermanager/controller/gateway/source.go` and add typed compilation where needed; add the typed store in `internal/adminapi/store/`, wire it in `store.NewSet` and `service.NewSet`, add resource error codes in `internal/adminapi/errno/`, and add/register its thin handler in `internal/adminapi/handler/`; add the Console API and feature module. Regenerate generated code. |
| Add an AI model protocol | Add a provider file or package under `internal/aiproxy/model/` (alongside `openai.go` and `usage.go`), following the request/response and streaming boundaries in `internal/aiproxy/model/proxy.go`; wire it to `model.Proxy` and add protocol-focused coverage. |
| Add a Console feature | Add the module under `web/console/src/features/<domain>/`, using one of `auth/`, `resources/`, `forms/`, `detail/`, `security/`, or `observability/`; place generated wire types under `src/api/generated/` and keep domain behavior in `src/domain/`. |
