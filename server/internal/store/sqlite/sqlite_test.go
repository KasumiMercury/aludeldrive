package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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

	home := store.Space{ID: a.SpaceID, Name: "home", RootItemID: a.RootItemID, Rev: 0, WindowsNames: store.WindowsNamesRename, Role: store.RoleOwner}
	older := store.Space{ID: store.NewID(), Name: "older", RootItemID: store.NewID(), Rev: 5, WindowsNames: store.WindowsNamesAllow, Role: store.RoleViewer}

	if _, err := st.db.ExecContext(ctx,
		"INSERT INTO spaces (id, name, root_item_id, rev, min_cursor, windows_names, created_at) VALUES (?, ?, ?, ?, 0, ?, 1)",
		older.ID, older.Name, older.RootItemID, older.Rev, older.WindowsNames); err != nil {
		t.Fatal(err)
	}

	if _, err := st.db.ExecContext(ctx, "INSERT INTO space_members (space_id, user_id, role) VALUES (?, ?, ?)", older.ID, a.UserID, older.Role); err != nil {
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

	if got, err := st.GetSpace(ctx, a.UserID, older.ID); err != nil || got != older {
		t.Fatalf("space = %+v, %v; want %+v", got, err, older)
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

func TestItems(t *testing.T) {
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

	insert := func(spaceID, parentID store.ID, name string, nameKey, originalName, deletedAt any, kind store.ItemKind) (store.ID, error) {
		id := store.NewID()
		_, err := st.db.ExecContext(ctx,
			"INSERT INTO items (id, space_id, parent_id, name, name_key, original_name, kind, rev, created_at, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, 4, 1234, ?)",
			id, spaceID, parentID, name, nameKey, originalName, kind, deletedAt)

		return id, err
	}
	mustInsert := func(spaceID, parentID store.ID, name string, nameKey, originalName, deletedAt any, kind store.ItemKind) store.ID {
		t.Helper()

		id, err := insert(spaceID, parentID, name, nameKey, originalName, deletedAt, kind)
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	mustInsert(a.SpaceID, a.RootItemID, "C", "c", nil, nil, store.ItemKindFile)
	folder := mustInsert(a.SpaceID, a.RootItemID, "A", "a", "A?", nil, store.ItemKindFolder)
	mustInsert(a.SpaceID, a.RootItemID, "B", "b", nil, nil, store.ItemKindFile)
	mustInsert(a.SpaceID, folder, "A", "a", nil, nil, store.ItemKindFile)
	mustInsert(b.SpaceID, b.RootItemID, "other", "other", nil, nil, store.ItemKindFile)
	deleted := mustInsert(a.SpaceID, a.RootItemID, "gone", nil, nil, 1, store.ItemKindFile)
	mustInsert(a.SpaceID, a.RootItemID, "gone", nil, nil, 2, store.ItemKindFile)
	mustInsert(a.SpaceID, a.RootItemID, "keyed", "keyed", nil, 3, store.ItemKindFile)

	if _, err := insert(a.SpaceID, a.RootItemID, "a", "a", nil, nil, store.ItemKindFile); err == nil {
		t.Fatal("duplicate name key accepted")
	}

	root, err := st.GetItem(ctx, a.SpaceID, a.RootItemID)
	if err != nil || root.ID != a.RootItemID || root.SpaceID != a.SpaceID || root.ParentID != nil ||
		root.Name != "" || root.NameKey != "" || root.Kind != store.ItemKindFolder || root.Rev != 0 {
		t.Fatalf("root = %+v, %v", root, err)
	}

	got, err := st.GetItem(ctx, a.SpaceID, folder)
	want := store.Item{
		ID: folder, SpaceID: a.SpaceID, ParentID: &a.RootItemID, Name: "A", NameKey: "a", OriginalName: "A?",
		Kind: store.ItemKindFolder, Rev: 4, CreatedAt: time.UnixMilli(1234),
	}

	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("item = %+v, %v; want %+v", got, err, want)
	}

	for name, ids := range map[string][2]store.ID{
		"another space": {b.SpaceID, folder},
		"deleted":       {a.SpaceID, deleted},
		"missing":       {a.SpaceID, store.NewID()},
	} {
		if _, err := st.GetItem(ctx, ids[0], ids[1]); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	for _, tc := range []struct {
		name    string
		spaceID store.ID
		parent  store.ID
		after   string
		limit   int
		want    []string
	}{
		{"all", a.SpaceID, a.RootItemID, "", 10, []string{"a", "b", "c"}},
		{"limit", a.SpaceID, a.RootItemID, "", 2, []string{"a", "b"}},
		{"after", a.SpaceID, a.RootItemID, "a", 10, []string{"b", "c"}},
		{"after and limit", a.SpaceID, a.RootItemID, "a", 1, []string{"b"}},
		{"past the end", a.SpaceID, a.RootItemID, "c", 10, nil},
		{"subfolder", a.SpaceID, folder, "", 10, []string{"a"}},
		{"another space", b.SpaceID, a.RootItemID, "", 10, nil},
	} {
		items, err := st.ListChildren(ctx, tc.spaceID, tc.parent, tc.after, tc.limit)
		if err != nil {
			t.Fatal(err)
		}

		var keys []string

		for _, item := range items {
			if item.ParentID == nil || *item.ParentID != tc.parent {
				t.Fatalf("%s: parent of %+v", tc.name, item)
			}

			keys = append(keys, item.NameKey)
		}

		if !slices.Equal(keys, tc.want) {
			t.Fatalf("%s: keys = %v, want %v", tc.name, keys, tc.want)
		}
	}
}

func TestCreateItem(t *testing.T) {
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

	addOp := func() store.PendingOp {
		t.Helper()

		op := store.PendingOp{
			ID: store.NewID(), SpaceID: a.SpaceID, Kind: store.PendingOpCreateFolder, Payload: "{}", CreatedAt: time.UnixMilli(1234),
		}
		if err := st.AddPendingOp(ctx, op); err != nil {
			t.Fatal(err)
		}

		return op
	}
	check := func(wantOps, wantRev int64) {
		t.Helper()

		var ops, rev int64
		if err := st.db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM pending_ops), rev FROM spaces WHERE id = ?", a.SpaceID).Scan(&ops, &rev); err != nil {
			t.Fatal(err)
		}

		if ops != wantOps || rev != wantRev {
			t.Fatalf("pending ops = %d, rev = %d; want %d, %d", ops, rev, wantOps, wantRev)
		}
	}

	op := addOp()

	if err := st.DeletePendingOp(ctx, op.ID); err != nil {
		t.Fatal(err)
	}

	check(0, 0)

	item := store.Item{
		ID: store.NewID(), SpaceID: a.SpaceID, ParentID: &a.RootItemID, Name: "A_", NameKey: "a_", OriginalName: "A?",
		Kind: store.ItemKindFolder, Rev: 0, CreatedAt: time.UnixMilli(1234),
	}
	other, op := addOp(), addOp()

	created, err := st.CreateItem(ctx, op.ID, item)
	if err != nil {
		t.Fatal(err)
	}

	item.Rev = 1
	if stored, err := st.GetItem(ctx, a.SpaceID, item.ID); err != nil || !reflect.DeepEqual(created, item) || !reflect.DeepEqual(stored, item) {
		t.Fatalf("created = %+v, stored = %+v, %v; want %+v", created, stored, err, item)
	}

	check(1, 1)

	duplicate := item
	duplicate.ID = store.NewID()

	if _, err := st.CreateItem(ctx, other.ID, duplicate); err == nil {
		t.Fatal("duplicate name key accepted")
	}

	check(1, 1)

	for _, tc := range []struct {
		name     string
		spaceID  store.ID
		parentID store.ID
		key      string
		want     bool
	}{
		{"same", a.SpaceID, a.RootItemID, "a_", true},
		{"another key", a.SpaceID, a.RootItemID, "a", false},
		{"another parent", a.SpaceID, item.ID, "a_", false},
		{"another space", store.NewID(), a.RootItemID, "a_", false},
	} {
		if taken, err := st.NameTaken(ctx, tc.spaceID, tc.parentID, tc.key); err != nil || taken != tc.want {
			t.Fatalf("%s: taken = %v, %v", tc.name, taken, err)
		}
	}

	if _, err := st.db.ExecContext(ctx, "UPDATE items SET deleted_at = 1, name_key = NULL WHERE id = ?", item.ID); err != nil {
		t.Fatal(err)
	}

	if taken, err := st.NameTaken(ctx, a.SpaceID, a.RootItemID, "a_"); err != nil || taken {
		t.Fatalf("name of a deleted item: taken = %v, %v", taken, err)
	}

	for id, want := range map[store.ID]bool{item.ID: true, a.RootItemID: true, duplicate.ID: false} {
		if used, err := st.ItemIDUsed(ctx, id); err != nil || used != want {
			t.Fatalf("used = %v, %v; want %v", used, err, want)
		}
	}
}

func TestPendingOps(t *testing.T) {
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "aludel.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = st.Close() }()

	if ops, err := st.ListPendingOps(ctx); err != nil || len(ops) != 0 {
		t.Fatalf("pending ops = %+v, %v; want none", ops, err)
	}

	space := store.NewID()
	first := store.PendingOp{ID: store.NewID(), SpaceID: store.NewID(), Kind: 7, Payload: "broken", CreatedAt: time.UnixMilli(2)}
	second := store.PendingOp{ID: store.NewID(), SpaceID: space, Kind: store.PendingOpCreateFolder, Payload: "{}", CreatedAt: time.UnixMilli(2)}
	oldest := store.PendingOp{ID: store.NewID(), SpaceID: space, Kind: store.PendingOpCreateFolder, Payload: "{}", CreatedAt: time.UnixMilli(1)}

	for _, op := range []store.PendingOp{second, first, oldest} {
		if err := st.AddPendingOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}

	want := []store.PendingOp{oldest, first, second}
	if ops, err := st.ListPendingOps(ctx); err != nil || !reflect.DeepEqual(ops, want) {
		t.Fatalf("pending ops = %+v, %v; want %+v", ops, err, want)
	}
}
