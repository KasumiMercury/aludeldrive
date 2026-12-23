-- name: FindSession :one
SELECT u.id AS user_id, u.name AS user_name, d.id AS device_id, d.name AS device_name
FROM access_tokens a
JOIN devices d ON d.id = a.device_id
JOIN users u ON u.id = d.user_id
WHERE a.token_hash = ? AND a.expires_at > ? AND d.revoked_at IS NULL;

-- name: ListUsers :many
SELECT id, name FROM users ORDER BY created_at, id;

-- name: ListIdentities :many
SELECT user_id, provider_id, subject, display FROM identities ORDER BY linked_at, issuer, subject;

-- name: ListSpaces :many
SELECT s.id, s.name, s.root_item_id, s.rev, s.windows_names
FROM spaces s
JOIN space_members m ON m.space_id = s.id
WHERE m.user_id = ?
ORDER BY s.created_at, s.id;

-- name: GetSpace :one
SELECT s.id, s.name, s.root_item_id, s.rev, s.windows_names
FROM spaces s
JOIN space_members m ON m.space_id = s.id
WHERE m.user_id = ? AND s.id = ?;

-- name: GetItem :one
SELECT id, space_id, parent_id, name, name_key, original_name, kind, rev, created_at
FROM items
WHERE space_id = ? AND id = ? AND deleted_at IS NULL;

-- name: ListChildren :many
SELECT id, space_id, parent_id, name, name_key, original_name, kind, rev, created_at
FROM items
WHERE space_id = ? AND parent_id = ? AND name_key > ? AND deleted_at IS NULL
ORDER BY name_key
LIMIT ?;
