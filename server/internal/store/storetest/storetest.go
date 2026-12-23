package storetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type Account struct {
	Token      string
	UserID     store.ID
	DeviceID   store.ID
	SpaceID    store.ID
	RootItemID store.ID
}

func Seed(ctx context.Context, conn *sql.DB, expiresAt time.Time) (Account, error) {
	a := Account{
		Token:      rand.Text(),
		UserID:     store.NewID(),
		DeviceID:   store.NewID(),
		SpaceID:    store.NewID(),
		RootItemID: store.NewID(),
	}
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
		{
			"INSERT INTO spaces (id, name, root_item_id, rev, min_cursor, windows_names, created_at) VALUES (?, 'home', ?, 0, 0, ?, ?)",
			[]any{a.SpaceID, a.RootItemID, store.WindowsNamesRename, now},
		},
		{"INSERT INTO space_members (space_id, user_id, role) VALUES (?, ?, 0)", []any{a.SpaceID, a.UserID}},
		{
			"INSERT INTO items (id, space_id, name, name_key, kind, rev, created_at) VALUES (?, ?, '', '', ?, 0, ?)",
			[]any{a.RootItemID, a.SpaceID, store.ItemKindFolder, now},
		},
	} {
		if _, err := conn.ExecContext(ctx, q.sql, q.args...); err != nil {
			return Account{}, err
		}
	}

	return a, nil
}
