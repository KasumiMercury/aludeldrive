package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/storetest"
)

func TestStore(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "with space?#%.db")

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = st.Close() }()

	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("database file = %v, %v", info, err)
	}

	if users, err := st.ListUsers(ctx); err != nil || len(users) != 0 {
		t.Fatalf("empty store users = %v, %v", users, err)
	}

	expires := time.Now().Add(time.Hour).Truncate(time.Millisecond)

	a, err := storetest.Seed(ctx, st.db, expires)
	if err != nil {
		t.Fatal(err)
	}

	hash := store.HashToken(a.Token)

	got, err := st.FindSession(ctx, hash, expires.Add(-time.Millisecond))
	want := store.Session{UserID: a.UserID, UserName: "owner", DeviceID: a.DeviceID, DeviceName: "laptop"}

	if err != nil || got != want {
		t.Fatalf("session = %+v, %v; want %+v", got, err, want)
	}

	if _, err := st.FindSession(ctx, hash, expires); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired token: %v", err)
	}

	if _, err := st.FindSession(ctx, store.HashToken("other"), time.Now()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}

	users, err := st.ListUsers(ctx)
	if err != nil || len(users) != 1 || users[0].ID != a.UserID || len(users[0].Identities) != 1 || users[0].Identities[0].Display != "octocat" {
		t.Fatalf("users = %+v, %v", users, err)
	}

	if _, err := st.db.ExecContext(ctx, "INSERT INTO access_tokens (token_hash, device_id, expires_at) VALUES (?, ?, 1)",
		store.HashToken("orphan"), store.NewID()); err == nil {
		t.Fatal("token for a missing device accepted")
	}

	if _, err := st.db.ExecContext(ctx, "UPDATE devices SET revoked_at = 1"); err != nil {
		t.Fatal(err)
	}

	if _, err := st.FindSession(ctx, hash, time.Now()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoked device: %v", err)
	}
}

func TestSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aludel.db")

	latest, err := Migrate(path)
	if err != nil {
		t.Fatal(err)
	}

	if again, err := Migrate(path); err != nil || again != latest {
		t.Fatalf("second migrate = %d, %v", again, err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	for name, set := range map[string]string{
		"older": "UPDATE schema_migrations SET version = 0, dirty = false",
		"newer": "UPDATE schema_migrations SET version = 9999, dirty = false",
		"dirty": "UPDATE schema_migrations SET version = 1, dirty = true",
	} {
		conn, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := conn.ExecContext(context.Background(), set); err != nil {
			t.Fatal(err)
		}

		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}

		if st, err := Open(path); err == nil {
			_ = st.Close()

			t.Fatalf("%s schema accepted", name)
		}
	}
}
