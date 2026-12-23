package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type Account struct {
	Token    string
	UserID   store.ID
	DeviceID store.ID
}

func Seed(ctx context.Context, conn *sql.DB, expiresAt time.Time) (Account, error) {
	a := Account{Token: rand.Text(), UserID: store.NewID(), DeviceID: store.NewID()}
	now := time.Now().UnixMilli()

	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users (id, name, created_at) VALUES (?, 'owner', ?)", []any{a.UserID, now}},
		{
			"INSERT INTO identities (issuer, subject, user_id, provider_id, display, linked_at) VALUES ('https://github.com', ?, ?, 'github', 'octocat', ?)",
			[]any{a.UserID.String(), a.UserID, now},
		},
		{
			"INSERT INTO devices (id, user_id, name, refresh_token_hash, created_at, last_used_at) VALUES (?, ?, 'laptop', ?, ?, ?)",
			[]any{a.DeviceID, a.UserID, store.HashToken(rand.Text()), now, now},
		},
		{
			"INSERT INTO access_tokens (token_hash, device_id, expires_at) VALUES (?, ?, ?)",
			[]any{store.HashToken(a.Token), a.DeviceID, expiresAt.UnixMilli()},
		},
	} {
		if _, err := conn.ExecContext(ctx, q.sql, q.args...); err != nil {
			return Account{}, err
		}
	}

	return a, nil
}
