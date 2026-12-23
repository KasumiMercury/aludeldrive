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
