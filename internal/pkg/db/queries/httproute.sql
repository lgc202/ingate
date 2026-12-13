-- name: UpsertHTTPRoute :exec
INSERT INTO httproutes (namespace, name, display_name, parents, rules, rate_limit, version, created_at, updated_at)
VALUES (
    sqlc.arg(namespace),
    sqlc.arg(name),
    sqlc.arg(display_name),
    sqlc.arg(parents),
    sqlc.arg(rules),
    sqlc.arg(rate_limit),
    sqlc.arg(version),
    sqlc.arg(created_at),
    now()
)
ON CONFLICT (namespace, name) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    parents = EXCLUDED.parents,
    rules = EXCLUDED.rules,
    rate_limit = EXCLUDED.rate_limit,
    version = EXCLUDED.version,
    created_at = EXCLUDED.created_at,
    updated_at = now();

-- name: DeleteHTTPRoute :exec
DELETE FROM httproutes
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: ListHTTPRouteKeys :many
SELECT namespace, name
FROM httproutes
ORDER BY namespace, name;

-- name: GetHTTPRoute :one
SELECT id, namespace, name, display_name, parents, rules, rate_limit, version, created_at, updated_at
FROM httproutes
WHERE namespace = sqlc.arg(namespace)
  AND name = sqlc.arg(name);

-- name: CountHTTPRoutes :one
SELECT count(*)
FROM httproutes
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
  AND (sqlc.narg(gateway_filter)::jsonb IS NULL OR parents @> sqlc.narg(gateway_filter))
  AND (sqlc.narg(backend_filter)::jsonb IS NULL OR rules @> sqlc.narg(backend_filter));

-- name: ListHTTPRoutes :many
SELECT id, namespace, name, display_name, parents, rules, rate_limit, version, created_at, updated_at
FROM httproutes
WHERE namespace = sqlc.arg(namespace)
  AND (sqlc.narg(display_name)::text IS NULL OR display_name LIKE sqlc.narg(display_name) ESCAPE '!')
  AND (sqlc.narg(gateway_filter)::jsonb IS NULL OR parents @> sqlc.narg(gateway_filter))
  AND (sqlc.narg(backend_filter)::jsonb IS NULL OR rules @> sqlc.narg(backend_filter))
ORDER BY name
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;
