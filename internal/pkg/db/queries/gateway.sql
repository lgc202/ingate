-- name: UpsertGateway :exec
INSERT INTO gateways (namespace, name, display_name, listeners, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(listeners),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    listeners = EXCLUDED.listeners,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteGateway :exec
DELETE FROM gateways
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListGatewayKeys :many
SELECT namespace, name
FROM gateways
ORDER BY namespace, name;

-- name: GetGateway :one
SELECT id, namespace, name, display_name, listeners, version, created_at, updated_at
FROM gateways
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: CountGateways :one
SELECT count(*)
FROM gateways
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!');

-- name: ListGateways :many
SELECT id, namespace, name, display_name, listeners, version, created_at, updated_at
FROM gateways
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
