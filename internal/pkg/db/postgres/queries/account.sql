-- name: CreateAccountWithID :exec
INSERT INTO accounts (id, username, password_hash, session_version, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(username), sqlc.arg(password_hash), sqlc.arg(session_version), now(), now());

-- name: CreateAccount :exec
INSERT INTO accounts (username, password_hash, session_version, created_at, updated_at)
VALUES (sqlc.arg(username), sqlc.arg(password_hash), sqlc.arg(session_version), now(), now());

-- name: GetAccount :one
SELECT id, username, password_hash, session_version, created_at, updated_at
FROM accounts
WHERE id = sqlc.arg(id);

-- name: GetAccountByUsername :one
SELECT id, username, password_hash, session_version, created_at, updated_at
FROM accounts
WHERE username = sqlc.arg(username);

-- name: LockAccountSessionVersion :one
SELECT session_version
FROM accounts
WHERE id = sqlc.arg(id)
FOR UPDATE;

-- name: UpdateAccountPassword :execrows
UPDATE accounts
SET password_hash = sqlc.arg(new_hash),
    session_version = session_version + 1,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND password_hash = sqlc.arg(old_hash);
