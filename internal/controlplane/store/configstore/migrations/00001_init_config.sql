-- +goose Up
CREATE SEQUENCE IF NOT EXISTS ingate_spec_revision_seq START 1;

CREATE TABLE namespaces (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    name TEXT NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, name)
);

CREATE INDEX idx_namespaces_cluster_rev ON namespaces (cluster, spec_revision);

CREATE TABLE credentials (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    credential_type TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    payload_encrypted BYTEA NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_credentials_cluster_rev ON credentials (cluster, spec_revision);
CREATE INDEX idx_credentials_ns_type ON credentials (cluster, namespace, credential_type);

CREATE TABLE gateways (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_gateways_cluster_rev ON gateways (cluster, spec_revision);

CREATE TABLE backends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_backends_cluster_rev ON backends (cluster, spec_revision);

CREATE TABLE ai_backends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_ai_backends_cluster_rev ON ai_backends (cluster, spec_revision);

CREATE TABLE mcp_backends (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_mcp_backends_cluster_rev ON mcp_backends (cluster, spec_revision);

CREATE TABLE http_routes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_http_routes_cluster_rev ON http_routes (cluster, spec_revision);

CREATE TABLE model_routes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_model_routes_cluster_rev ON model_routes (cluster, spec_revision);

CREATE TABLE mcp_routes (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_mcp_routes_cluster_rev ON mcp_routes (cluster, spec_revision);

CREATE TABLE consumers (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    uid TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_consumers_cluster_rev ON consumers (cluster, spec_revision);

CREATE TABLE consumer_keys (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    consumer_name TEXT NOT NULL,
    key_hash TEXT NOT NULL,
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name),
    UNIQUE (cluster, namespace, key_hash)
);

CREATE INDEX idx_consumer_keys_cluster_rev ON consumer_keys (cluster, spec_revision);
CREATE INDEX idx_consumer_keys_consumer ON consumer_keys (cluster, namespace, consumer_name);

CREATE TABLE account_rules (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_account_rules_cluster_rev ON account_rules (cluster, spec_revision);

CREATE TABLE blocked_accounts (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    principal TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, principal)
);

CREATE INDEX idx_blocked_accounts_cluster_rev ON blocked_accounts (cluster, spec_revision);

CREATE TABLE model_pricings (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_model_pricings_cluster_rev ON model_pricings (cluster, spec_revision);

CREATE TABLE budget_policies (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    namespace TEXT NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    spec JSONB NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    spec_revision BIGINT NOT NULL DEFAULT nextval('ingate_spec_revision_seq'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, namespace, name)
);

CREATE INDEX idx_budget_policies_cluster_rev ON budget_policies (cluster, spec_revision);

CREATE TABLE release_snapshots (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cluster TEXT NOT NULL DEFAULT 'default',
    revision BIGINT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (cluster, revision)
);

CREATE INDEX idx_release_snapshots_cluster_created ON release_snapshots (cluster, revision DESC);

-- +goose Down
DROP TABLE IF EXISTS release_snapshots;
DROP TABLE IF EXISTS budget_policies;
DROP TABLE IF EXISTS model_pricings;
DROP TABLE IF EXISTS blocked_accounts;
DROP TABLE IF EXISTS account_rules;
DROP TABLE IF EXISTS consumer_keys;
DROP TABLE IF EXISTS consumers;
DROP TABLE IF EXISTS mcp_routes;
DROP TABLE IF EXISTS model_routes;
DROP TABLE IF EXISTS http_routes;
DROP TABLE IF EXISTS mcp_backends;
DROP TABLE IF EXISTS ai_backends;
DROP TABLE IF EXISTS backends;
DROP TABLE IF EXISTS gateways;
DROP TABLE IF EXISTS credentials;
DROP TABLE IF EXISTS namespaces;
DROP SEQUENCE IF EXISTS ingate_spec_revision_seq;
