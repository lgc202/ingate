-- +goose Up
CREATE TABLE gateways (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    listeners JSONB NOT NULL DEFAULT '[]'::jsonb,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE gateways IS 'Gateway 网关资源查询投影表';
COMMENT ON COLUMN gateways.id IS '投影记录主键 ID';
COMMENT ON COLUMN gateways.namespace IS '资源所属命名空间';
COMMENT ON COLUMN gateways.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN gateways.display_name IS '展示名称';
COMMENT ON COLUMN gateways.listeners IS '监听器配置列表（JSONB）';
COMMENT ON COLUMN gateways.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN gateways.created_at IS '源资源创建时间';
COMMENT ON COLUMN gateways.updated_at IS '投影记录更新时间';

CREATE TABLE backends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    endpoints JSONB NOT NULL DEFAULT '[]'::jsonb,
    tls JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE backends IS 'Backend 网络后端资源查询投影表';
COMMENT ON COLUMN backends.id IS '投影记录主键 ID';
COMMENT ON COLUMN backends.namespace IS '资源所属命名空间';
COMMENT ON COLUMN backends.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN backends.display_name IS '展示名称';
COMMENT ON COLUMN backends.endpoints IS '上游网络端点列表（JSONB）';
COMMENT ON COLUMN backends.tls IS '上游 TLS 配置（JSONB）';
COMMENT ON COLUMN backends.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN backends.created_at IS '源资源创建时间';
COMMENT ON COLUMN backends.updated_at IS '投影记录更新时间';

CREATE TABLE httproutes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    parents JSONB NOT NULL DEFAULT '[]'::jsonb,
    rules JSONB NOT NULL DEFAULT '[]'::jsonb,
    rate_limit JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE httproutes IS 'HTTPRoute 路由资源查询投影表';
COMMENT ON COLUMN httproutes.id IS '投影记录主键 ID';
COMMENT ON COLUMN httproutes.namespace IS '资源所属命名空间';
COMMENT ON COLUMN httproutes.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN httproutes.display_name IS '展示名称';
COMMENT ON COLUMN httproutes.parents IS '关联的父级网关引用列表（JSONB）';
COMMENT ON COLUMN httproutes.rules IS 'HTTP 路由匹配与转发规则列表（JSONB）';
COMMENT ON COLUMN httproutes.rate_limit IS '路由级限流配置（JSONB）';
COMMENT ON COLUMN httproutes.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN httproutes.created_at IS '源资源创建时间';
COMMENT ON COLUMN httproutes.updated_at IS '投影记录更新时间';

CREATE INDEX idx_httproutes_parents_gin ON httproutes USING GIN (parents jsonb_path_ops);
CREATE INDEX idx_httproutes_rules_gin ON httproutes USING GIN (rules jsonb_path_ops);

CREATE TABLE aibackends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    backend_name TEXT NOT NULL,
    schema_name TEXT NOT NULL,
    schema_prefix TEXT NOT NULL DEFAULT '',
    security_policy JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE aibackends IS 'AIBackend 模型上游资源查询投影表';
COMMENT ON COLUMN aibackends.id IS '投影记录主键 ID';
COMMENT ON COLUMN aibackends.namespace IS '资源所属命名空间';
COMMENT ON COLUMN aibackends.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN aibackends.display_name IS '展示名称';
COMMENT ON COLUMN aibackends.backend_name IS '引用的底层 Backend 资源名称';
COMMENT ON COLUMN aibackends.schema_name IS '上游模型协议类型（如 OpenAI、Anthropic）';
COMMENT ON COLUMN aibackends.schema_prefix IS '上游接口路径前缀';
COMMENT ON COLUMN aibackends.security_policy IS '上游鉴权安全策略配置（JSONB）';
COMMENT ON COLUMN aibackends.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN aibackends.created_at IS '源资源创建时间';
COMMENT ON COLUMN aibackends.updated_at IS '投影记录更新时间';

CREATE TABLE mcpbackends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    backend_name TEXT NOT NULL,
    path TEXT NOT NULL,
    security_policy JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE mcpbackends IS 'MCPBackend 上游资源查询投影表';
COMMENT ON COLUMN mcpbackends.id IS '投影记录主键 ID';
COMMENT ON COLUMN mcpbackends.namespace IS '资源所属命名空间';
COMMENT ON COLUMN mcpbackends.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN mcpbackends.display_name IS '展示名称';
COMMENT ON COLUMN mcpbackends.backend_name IS '引用的底层 Backend 资源名称';
COMMENT ON COLUMN mcpbackends.path IS '上游 MCP 服务路径';
COMMENT ON COLUMN mcpbackends.security_policy IS '上游鉴权安全策略配置（JSONB）';
COMMENT ON COLUMN mcpbackends.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN mcpbackends.created_at IS '源资源创建时间';
COMMENT ON COLUMN mcpbackends.updated_at IS '投影记录更新时间';

CREATE TABLE modelroutes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    parents JSONB NOT NULL DEFAULT '[]'::jsonb,
    rules JSONB NOT NULL DEFAULT '[]'::jsonb,
    authentication JSONB,
    rate_limit JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE modelroutes IS 'ModelRoute 模型路由资源查询投影表';
COMMENT ON COLUMN modelroutes.id IS '投影记录主键 ID';
COMMENT ON COLUMN modelroutes.namespace IS '资源所属命名空间';
COMMENT ON COLUMN modelroutes.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN modelroutes.display_name IS '展示名称';
COMMENT ON COLUMN modelroutes.parents IS '关联的父级网关引用列表（JSONB）';
COMMENT ON COLUMN modelroutes.rules IS '模型匹配与多上游分流/降级规则列表（JSONB）';
COMMENT ON COLUMN modelroutes.authentication IS '调用方鉴权与授权配置（JSONB）';
COMMENT ON COLUMN modelroutes.rate_limit IS '路由级与调用方限流/Token 配额配置（JSONB）';
COMMENT ON COLUMN modelroutes.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN modelroutes.created_at IS '源资源创建时间';
COMMENT ON COLUMN modelroutes.updated_at IS '投影记录更新时间';

CREATE INDEX idx_modelroutes_parents_gin ON modelroutes USING GIN (parents jsonb_path_ops);
CREATE INDEX idx_modelroutes_rules_gin ON modelroutes USING GIN (rules jsonb_path_ops);

CREATE TABLE mcproutes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    parents JSONB NOT NULL DEFAULT '[]'::jsonb,
    path TEXT NOT NULL,
    backend_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    authentication JSONB,
    rate_limit JSONB,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (namespace, name)
);

COMMENT ON TABLE mcproutes IS 'MCPRoute 路由资源查询投影表';
COMMENT ON COLUMN mcproutes.id IS '投影记录主键 ID';
COMMENT ON COLUMN mcproutes.namespace IS '资源所属命名空间';
COMMENT ON COLUMN mcproutes.name IS '资源名称（命名空间内唯一）';
COMMENT ON COLUMN mcproutes.display_name IS '展示名称';
COMMENT ON COLUMN mcproutes.parents IS '关联的父级网关引用列表（JSONB）';
COMMENT ON COLUMN mcproutes.path IS '对外暴露的 MCP 入口路径';
COMMENT ON COLUMN mcproutes.backend_refs IS '聚合的 MCPBackend 上游引用列表（JSONB）';
COMMENT ON COLUMN mcproutes.authentication IS '调用方鉴权与工具授权配置（JSONB）';
COMMENT ON COLUMN mcproutes.rate_limit IS '路由级与调用方限流配置（JSONB）';
COMMENT ON COLUMN mcproutes.version IS '源 API Server 资源版本（resourceVersion）';
COMMENT ON COLUMN mcproutes.created_at IS '源资源创建时间';
COMMENT ON COLUMN mcproutes.updated_at IS '投影记录更新时间';

CREATE INDEX idx_mcproutes_parents_gin ON mcproutes USING GIN (parents jsonb_path_ops);
CREATE INDEX idx_mcproutes_backend_refs_gin ON mcproutes USING GIN (backend_refs jsonb_path_ops);

-- +goose Down
DROP TABLE mcproutes;
DROP TABLE modelroutes;
DROP TABLE mcpbackends;
DROP TABLE aibackends;
DROP TABLE httproutes;
DROP TABLE backends;
DROP TABLE gateways;
