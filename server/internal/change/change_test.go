package change

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/names"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/sqlite"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/storetest"
)

type fixture struct {
	store   *sqlite.Store
	conn    *sql.DB
	dataDir string
	space   store.Space
	files   string
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	dataDir := t.TempDir()
	st, conn := openStore(t, dataDir)
	space := seedSpace(t, st, conn)

	return fixture{
		store: st, conn: conn, dataDir: dataDir, space: space,
		files: filepath.Join(dataDir, "spaces", space.ID.String(), "files"),
	}
}

func openStore(t *testing.T, dataDir string) (*sqlite.Store, *sql.DB) {
	t.Helper()

	path := filepath.Join(dataDir, "aludel.db")

	st, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = st.Close() })

	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return st, conn
}

func seedSpace(t *testing.T, st store.Store, conn *sql.DB) store.Space {
	t.Helper()

	a, err := storetest.Seed(context.Background(), conn, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	space, err := st.GetSpace(context.Background(), a.UserID, a.SpaceID)
	if err != nil {
		t.Fatal(err)
	}

	return space
}

func (f fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()

	if _, err := f.conn.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f fixture) checkCounts(t *testing.T, wantOps, wantRev int64) {
	t.Helper()

	var ops, rev int64
	if err := f.conn.QueryRowContext(context.Background(),
		"SELECT (SELECT COUNT(*) FROM pending_ops), rev FROM spaces WHERE id = ?", f.space.ID).Scan(&ops, &rev); err != nil {
		t.Fatal(err)
	}

	if ops != wantOps || rev != wantRev {
		t.Fatalf("pending ops = %d, rev = %d; want %d, %d", ops, rev, wantOps, wantRev)
	}
}

func (f fixture) checkFolder(t *testing.T, path string) {
	t.Helper()

	info, err := os.Stat(filepath.Join(f.files, path))
	if err != nil {
		t.Fatal(err)
	}

	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("%s mode = %v", path, info.Mode())
	}
}

func (f fixture) checkEntries(t *testing.T, want int) {
	t.Helper()

	entries, err := os.ReadDir(f.files)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	if len(entries) != want {
		t.Fatalf("entries = %v, want %d", entries, want)
	}
}

func mustCreate(t *testing.T, a *Applier, space store.Space, id, parentID store.ID, name string) store.Item {
	t.Helper()

	item, err := a.CreateFolder(context.Background(), space, id, parentID, name)
	if err != nil {
		t.Fatal(err)
	}

	return item
}

func TestCreateFolder(t *testing.T) {
	f := newFixture(t)
	a := New(f.store, f.dataDir)
	root := f.space.RootItemID

	docs := mustCreate(t, a, f.space, store.NewID(), root, "Docs")
	year := mustCreate(t, a, f.space, store.NewID(), docs.ID, "2026")
	month := mustCreate(t, a, f.space, store.NewID(), year.ID, "a:b")

	f.checkFolder(t, "Docs")
	f.checkFolder(t, filepath.Join("Docs", "2026"))
	f.checkFolder(t, filepath.Join("Docs", "2026", "a_b"))
	f.checkCounts(t, 0, 3)

	for _, tc := range []struct {
		got  store.Item
		want store.Item
	}{
		{docs, store.Item{
			ID: docs.ID, SpaceID: f.space.ID, ParentID: &root, Name: "Docs", NameKey: "docs", OriginalName: "",
			Kind: store.ItemKindFolder, Rev: 1, CreatedAt: docs.CreatedAt,
		}},
		{year, store.Item{
			ID: year.ID, SpaceID: f.space.ID, ParentID: &docs.ID, Name: "2026", NameKey: "2026", OriginalName: "",
			Kind: store.ItemKindFolder, Rev: 2, CreatedAt: year.CreatedAt,
		}},
		{month, store.Item{
			ID: month.ID, SpaceID: f.space.ID, ParentID: &year.ID, Name: "a_b", NameKey: "a_b", OriginalName: "a:b",
			Kind: store.ItemKindFolder, Rev: 3, CreatedAt: month.CreatedAt,
		}},
	} {
		stored, err := f.store.GetItem(context.Background(), f.space.ID, tc.want.ID)
		if err != nil || !reflect.DeepEqual(tc.got, tc.want) || !reflect.DeepEqual(stored, tc.want) {
			t.Fatalf("created = %+v, stored = %+v, %v; want %+v", tc.got, stored, err, tc.want)
		}
	}
}

func TestCreateFolderResend(t *testing.T) {
	for _, name := range []string{"Docs", "a:b"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			a := New(f.store, f.dataDir)
			id := store.NewID()

			first := mustCreate(t, a, f.space, id, f.space.RootItemID, name)
			second := mustCreate(t, a, f.space, id, f.space.RootItemID, name)

			if !reflect.DeepEqual(first, second) {
				t.Fatalf("resend = %+v, want %+v", second, first)
			}

			f.checkEntries(t, 1)
			f.checkCounts(t, 0, 1)
		})
	}
}

func TestCreateFolderRejects(t *testing.T) {
	f := newFixture(t)
	a := New(f.store, f.dataDir)
	root := f.space.RootItemID
	other := seedSpace(t, f.store, f.conn)

	docs := mustCreate(t, a, f.space, store.NewID(), root, "Docs")
	renamed := mustCreate(t, a, f.space, store.NewID(), root, "a:b")
	elsewhere := mustCreate(t, a, other, store.NewID(), other.RootItemID, "Elsewhere")

	file, deleted := store.NewID(), store.NewID()
	f.exec(t, "INSERT INTO items (id, space_id, parent_id, name, name_key, kind, rev, created_at) VALUES (?, ?, ?, 'file', 'file', ?, 1, 1)",
		file, f.space.ID, root, store.ItemKindFile)
	f.exec(t, "INSERT INTO items (id, space_id, parent_id, name, kind, rev, created_at, deleted_at) VALUES (?, ?, ?, 'Gone', ?, 1, 1, 1)",
		deleted, f.space.ID, root, store.ItemKindFolder)

	if err := os.WriteFile(filepath.Join(f.files, "occupied"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink("missing", filepath.Join(f.files, "dangling")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		label  string
		id     store.ID
		parent store.ID
		name   string
		want   error
	}{
		{"same id, another name", docs.ID, root, "Other", ErrIDUsed},
		{"same id, another parent", docs.ID, renamed.ID, "Docs", ErrIDUsed},
		{"renamed item by its new name", renamed.ID, root, "a_b", ErrIDUsed},
		{"id of a file", file, root, "file", ErrIDUsed},
		{"id of the root", root, root, "", ErrIDUsed},
		{"id used in another space", elsewhere.ID, root, "Elsewhere", ErrIDUsed},
		{"id of a deleted folder", deleted, root, "Gone", ErrIDUsed},
		{"taken name", store.NewID(), root, "docs", names.ErrTaken},
		{"invalid name", store.NewID(), root, "..", names.ErrInvalid},
		{"occupied path", store.NewID(), root, "occupied", ErrOccupied},
		{"dangling symlink", store.NewID(), root, "dangling", ErrOccupied},
		{"missing parent", store.NewID(), store.NewID(), "x", ErrParentNotFound},
		{"deleted parent", store.NewID(), deleted, "x", ErrParentNotFound},
		{"parent in another space", store.NewID(), other.RootItemID, "x", ErrParentNotFound},
		{"file as the parent", store.NewID(), file, "x", ErrNotFolder},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if _, err := a.CreateFolder(context.Background(), f.space, tc.id, tc.parent, tc.name); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}

			f.checkEntries(t, 4)
			f.checkCounts(t, 0, 2)
		})
	}
}

type hookedStore struct {
	store.Store

	afterAdd  func()
	createErr error
}

func (h hookedStore) AddPendingOp(ctx context.Context, op store.PendingOp) error {
	err := h.Store.AddPendingOp(ctx, op)

	h.afterAdd()

	return err
}

func (h hookedStore) CreateItem(ctx context.Context, opID store.ID, item store.Item) (store.Item, error) {
	if h.createErr != nil {
		return store.Item{}, h.createErr
	}

	return h.Store.CreateItem(ctx, opID, item)
}

func TestCreateFolderSurvivesCancel(t *testing.T) {
	f := newFixture(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := New(hookedStore{Store: f.store, afterAdd: cancel, createErr: nil}, f.dataDir)

	if _, err := a.CreateFolder(ctx, f.space, store.NewID(), f.space.RootItemID, "Docs"); err != nil {
		t.Fatal(err)
	}

	if ctx.Err() == nil {
		t.Fatal("the context was not canceled")
	}

	f.checkFolder(t, "Docs")
	f.checkCounts(t, 0, 1)
}

func TestMkdirFailureCancelsPendingOp(t *testing.T) {
	f := newFixture(t)
	docs := mustCreate(t, New(f.store, f.dataDir), f.space, store.NewID(), f.space.RootItemID, "Docs")

	if err := os.Remove(filepath.Join(f.files, "Docs")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := New(hookedStore{Store: f.store, afterAdd: func() {
		f.checkCounts(t, 1, 1)
		cancel()
	}, createErr: nil}, f.dataDir)

	if _, err := a.CreateFolder(ctx, f.space, store.NewID(), docs.ID, "2026"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v", err)
	}

	f.checkEntries(t, 0)
	f.checkCounts(t, 0, 1)
}

func TestCreateItemFailureKeepsPendingOp(t *testing.T) {
	f := newFixture(t)
	broken := errors.New("disk error")
	a := New(hookedStore{Store: f.store, afterAdd: func() {}, createErr: broken}, f.dataDir)
	id := store.NewID()

	if _, err := a.CreateFolder(context.Background(), f.space, id, f.space.RootItemID, "a:b"); !errors.Is(err, broken) {
		t.Fatalf("error = %v", err)
	}

	f.checkFolder(t, "a_b")
	f.checkCounts(t, 1, 0)

	var (
		spaceID store.ID
		kind    store.PendingOpKind
		payload string
	)

	if err := f.conn.QueryRowContext(context.Background(), "SELECT space_id, kind, payload FROM pending_ops").Scan(&spaceID, &kind, &payload); err != nil {
		t.Fatal(err)
	}

	var got map[string]string
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"item_id": id.String(), "parent_id": f.space.RootItemID.String(), "name": "a_b", "original_name": "a:b"}
	if spaceID != f.space.ID || kind != store.PendingOpCreateFolder || !reflect.DeepEqual(got, want) {
		t.Fatalf("pending op = %v, %v, %v; want %v", spaceID, kind, got, want)
	}
}

func TestConcurrentCreateFolder(t *testing.T) {
	const workers = 8

	for _, tc := range []struct {
		label   string
		request func(i int) (store.ID, string)
		folders int
	}{
		{"separate folders", func(i int) (store.ID, string) { return store.NewID(), strconv.Itoa(i) }, workers},
		{"same request", func() func(int) (store.ID, string) {
			id := store.NewID()

			return func(int) (store.ID, string) { return id, "a:b" }
		}(), 1},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newFixture(t)
			a := New(f.store, f.dataDir)
			revs := make([]int64, workers)

			var wg sync.WaitGroup
			for i := range workers {
				wg.Go(func() {
					id, name := tc.request(i)

					item, err := a.CreateFolder(context.Background(), f.space, id, f.space.RootItemID, name)
					if err != nil {
						t.Error(err)
					}

					revs[i] = item.Rev
				})
			}

			wg.Wait()

			distinct := make(map[int64]bool)
			for _, rev := range revs {
				distinct[rev] = true
			}

			if len(distinct) != tc.folders {
				t.Fatalf("revs = %v, want %d distinct", revs, tc.folders)
			}

			f.checkEntries(t, tc.folders)
			f.checkCounts(t, 0, int64(tc.folders))
		})
	}
}
