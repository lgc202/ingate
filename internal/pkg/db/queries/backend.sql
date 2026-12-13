-- name: UpsertBackend :exec
INSERT INTO backends (namespace, name, display_name, endpoints, tls, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(endpoints),
    sqlc.arg(tls),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    endpoints = EXCLUDED.endpoints,
    tls = EXCLUDED.tls,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteBackend :exec
DELETE FROM backends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListBackendKeys :many
SELECT namespace, name
FROM backends
ORDER BY namespace, name;

-- name: GetBackend :one
SELECT id, namespace, name, display_name, endpoints, tls, version, created_at, updated_at
FROM backends
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: GetBackendsByNames :many
SELECT id, namespace, name, display_name, endpoints, tls, version, created_at, updated_at
FROM backends
WHERE namespace = sqlc.arg(namespace)
  AND name = ANY(sqlc.arg(names)::text[])
ORDER BY name;

-- name: CountBackends :one
SELECT count(*)
FROM backends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!');

-- name: ListBackends :many
SELECT id, namespace, name, display_name, endpoints, tls, version, created_at, updated_at
FROM backends
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
