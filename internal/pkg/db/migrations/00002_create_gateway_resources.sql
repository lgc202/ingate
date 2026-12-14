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
