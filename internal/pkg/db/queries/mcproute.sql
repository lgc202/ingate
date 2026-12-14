-- name: UpsertMCPRoute :exec
INSERT INTO mcproutes (namespace, name, display_name, parents, path, backend_refs, authentication, rate_limit, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(parents),
    sqlc.arg(path),
    sqlc.arg(backend_refs),
    sqlc.arg(authentication),
    sqlc.arg(rate_limit),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    parents = EXCLUDED.parents,
    path = EXCLUDED.path,
    backend_refs = EXCLUDED.backend_refs,
    authentication = EXCLUDED.authentication,
    rate_limit = EXCLUDED.rate_limit,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteMCPRoute :exec
DELETE FROM mcproutes
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListMCPRouteKeys :many
SELECT namespace, name
FROM mcproutes
ORDER BY namespace, name;

-- name: GetMCPRoute :one
SELECT id, namespace, name, display_name, parents, path, backend_refs, authentication, rate_limit, version, created_at, updated_at
FROM mcproutes
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: CountMCPRoutes :one
SELECT count(*)
FROM mcproutes
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
  AND (sqlc.narg(gateway_filter)::jsonb IS NULL OR parents @> sqlc.narg(gateway_filter))
  AND (sqlc.narg(backend_filter)::jsonb IS NULL OR backend_refs @> sqlc.narg(backend_filter));

-- name: ListMCPRoutes :many
SELECT id, namespace, name, display_name, parents, path, backend_refs, authentication, rate_limit, version, created_at, updated_at
FROM mcproutes
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
  AND (sqlc.narg(gateway_filter)::jsonb IS NULL OR parents @> sqlc.narg(gateway_filter))
  AND (sqlc.narg(backend_filter)::jsonb IS NULL OR backend_refs @> sqlc.narg(backend_filter))
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
