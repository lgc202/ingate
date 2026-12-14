-- name: UpsertMCPBackend :exec
INSERT INTO mcpbackends (namespace, name, display_name, backend_name, path, security_policy, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(backend_name),
    sqlc.arg(path),
    sqlc.arg(security_policy),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    backend_name = EXCLUDED.backend_name,
    path = EXCLUDED.path,
    security_policy = EXCLUDED.security_policy,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteMCPBackend :exec
DELETE FROM mcpbackends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListMCPBackendKeys :many
SELECT namespace, name
FROM mcpbackends
ORDER BY namespace, name;

-- name: GetMCPBackend :one
SELECT id, namespace, name, display_name, backend_name, path, security_policy, version, created_at, updated_at
FROM mcpbackends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: CountMCPBackends :one
SELECT count(*)
FROM mcpbackends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!');

-- name: ListMCPBackends :many
SELECT id, namespace, name, display_name, backend_name, path, security_policy, version, created_at, updated_at
FROM mcpbackends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
