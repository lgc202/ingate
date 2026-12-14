-- name: UpsertAIBackend :exec
INSERT INTO aibackends (namespace, name, display_name, backend_name, schema_name, schema_prefix, security_policy, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(backend_name),
    sqlc.arg(schema_name),
    sqlc.arg(schema_prefix),
    sqlc.arg(security_policy),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    backend_name = EXCLUDED.backend_name,
    schema_name = EXCLUDED.schema_name,
    schema_prefix = EXCLUDED.schema_prefix,
    security_policy = EXCLUDED.security_policy,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteAIBackend :exec
DELETE FROM aibackends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListAIBackendKeys :many
SELECT namespace, name
FROM aibackends
ORDER BY namespace, name;

-- name: GetAIBackend :one
SELECT id, namespace, name, display_name, backend_name, schema_name, schema_prefix, security_policy, version, created_at, updated_at
FROM aibackends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: CountAIBackends :one
SELECT count(*)
FROM aibackends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!');

-- name: ListAIBackends :many
SELECT id, namespace, name, display_name, backend_name, schema_name, schema_prefix, security_policy, version, created_at, updated_at
FROM aibackends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
