package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestSpaces(t *testing.T) {
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "aludel.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = st.Close() }()

	a, err := storetest.Seed(ctx, st.db, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	b, err := storetest.Seed(ctx, st.db, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	home := store.Space{ID: a.SpaceID, Name: "home", RootItemID: a.RootItemID, Rev: 0, WindowsNames: store.WindowsNamesRename}
	older := store.Space{ID: store.NewID(), Name: "older", RootItemID: store.NewID(), Rev: 5, WindowsNames: store.WindowsNamesAllow}

	if _, err := st.db.ExecContext(ctx,
		"INSERT INTO spaces (id, name, root_item_id, rev, min_cursor, windows_names, created_at) VALUES (?, ?, ?, ?, 0, ?, 1)",
		older.ID, older.Name, older.RootItemID, older.Rev, older.WindowsNames); err != nil {
		t.Fatal(err)
	}

	if _, err := st.db.ExecContext(ctx, "INSERT INTO space_members (space_id, user_id, role) VALUES (?, ?, 0)", older.ID, a.UserID); err != nil {
		t.Fatal(err)
	}

	if got, err := st.ListSpaces(ctx, a.UserID); err != nil || !slices.Equal(got, []store.Space{older, home}) {
		t.Fatalf("spaces = %+v, %v", got, err)
	}

	if got, err := st.ListSpaces(ctx, store.NewID()); err != nil || len(got) != 0 {
		t.Fatalf("spaces of an unknown user = %+v, %v", got, err)
	}

	if got, err := st.GetSpace(ctx, a.UserID, a.SpaceID); err != nil || got != home {
		t.Fatalf("space = %+v, %v; want %+v", got, err, home)
	}

	if _, err := st.GetSpace(ctx, b.UserID, a.SpaceID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("space of another user: %v", err)
	}

	if _, err := st.GetSpace(ctx, a.UserID, store.NewID()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing space: %v", err)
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
