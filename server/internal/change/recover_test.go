package change

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

const crashEnv = "ALUDEL_TEST_CRASH"

type crashRequest struct {
	Point    string
	DataDir  string
	Space    store.Space
	ID       store.ID
	ParentID store.ID
	Name     string
}

type crashingStore struct {
	store.Store

	point string
}

func (c crashingStore) crashAt(point string) {
	if c.point != point {
		return
	}

	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		panic(err)
	}

	if err := p.Kill(); err != nil {
		panic(err)
	}

	select {}
}

func (c crashingStore) AddPendingOp(ctx context.Context, op store.PendingOp) error {
	c.crashAt("before AddPendingOp")

	err := c.Store.AddPendingOp(ctx, op)

	c.crashAt("after AddPendingOp")

	return err
}

func (c crashingStore) CreateItem(ctx context.Context, opID store.ID, item store.Item) (store.Item, error) {
	c.crashAt("before CreateItem")

	created, err := c.Store.CreateItem(ctx, opID, item)

	c.crashAt("after CreateItem")

	return created, err
}

func TestCrashChild(t *testing.T) {
	raw := os.Getenv(crashEnv)
	if raw == "" {
		t.Skip("runs only as a child process")
	}

	var req crashRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}

	st, _ := openStore(t, req.DataDir)
	a := New(crashingStore{Store: st, point: req.Point}, req.DataDir)

	mustCreate(t, a, req.Space, req.ID, req.ParentID, req.Name)
}

func crash(t *testing.T, req crashRequest) {
	t.Helper()

	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	child, err := os.StartProcess(exe, []string{exe, "-test.run=^TestCrashChild$"}, &os.ProcAttr{
		Dir:   "",
		Env:   append(os.Environ(), crashEnv+"="+string(raw)),
		Files: []*os.File{nil, os.Stdout, os.Stderr},
		Sys:   nil,
	})
	if err != nil {
		t.Fatal(err)
	}

	state, err := child.Wait()
	if err != nil {
		t.Fatal(err)
	}

	if status, ok := state.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		t.Fatalf("child ended with %v, want a kill", state)
	}
}

func (f fixture) checkTree(t *testing.T, want ...string) {
	t.Helper()

	var onDisk []string

	if err := filepath.WalkDir(f.files, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == f.files {
			return err
		}

		if !entry.IsDir() {
			t.Errorf("%s is not a folder", path)
		}

		rel, err := filepath.Rel(f.files, path)
		onDisk = append(onDisk, rel)

		return err
	}); err != nil {
		t.Fatal(err)
	}

	inDB := f.foldersInDB(t, f.space.RootItemID, "")

	slices.Sort(want)
	slices.Sort(onDisk)
	slices.Sort(inDB)

	if !slices.Equal(onDisk, want) || !slices.Equal(inDB, want) {
		t.Fatalf("on disk = %q, in the database = %q; want %q", onDisk, inDB, want)
	}
}

func (f fixture) foldersInDB(t *testing.T, parentID store.ID, parentPath string) []string {
	t.Helper()

	children, err := f.store.ListChildren(context.Background(), f.space.ID, parentID, "", 100)
	if err != nil {
		t.Fatal(err)
	}

	var paths []string

	for _, child := range children {
		path := filepath.Join(parentPath, child.Name)
		paths = append(append(paths, path), f.foldersInDB(t, child.ID, path)...)
	}

	return paths
}

func mustRecover(t *testing.T, a *Applier) {
	t.Helper()

	if err := a.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRecoverAfterCrash(t *testing.T) {
	for _, target := range []struct {
		label   string
		parents []string
		name    string
		path    string
	}{
		{"plain name", nil, "Docs", "Docs"},
		{"renamed", nil, "a:b", "a_b"},
		{"nested and renamed", []string{"Docs", "Docs/2026"}, "a:b", "Docs/2026/a_b"},
	} {
		for _, point := range []struct {
			label   string
			ops     int64
			onDisk  bool
			created bool
		}{
			{"before AddPendingOp", 0, false, false},
			{"after AddPendingOp", 1, false, false},
			{"before CreateItem", 1, true, false},
			{"after CreateItem", 0, true, true},
		} {
			t.Run(target.label+"/"+point.label, func(t *testing.T) {
				t.Parallel()

				f := newFixture(t)
				parentID := f.space.RootItemID

				for _, parent := range target.parents {
					parentID = mustCreate(t, New(f.store, f.dataDir), f.space, store.NewID(), parentID, filepath.Base(parent)).ID
				}

				if err := errors.Join(f.store.Close(), f.conn.Close()); err != nil {
					t.Fatal(err)
				}

				id := store.NewID()
				crash(t, crashRequest{
					Point: point.label, DataDir: f.dataDir, Space: f.space, ID: id, ParentID: parentID, Name: target.name,
				})

				f.store, f.conn = openStore(t, f.dataDir)
				before := int64(len(target.parents))
				after := before + 1

				crashedRev := before
				if point.created {
					crashedRev = after
				}

				f.checkCounts(t, point.ops, crashedRev)

				if _, err := os.Stat(filepath.Join(f.files, target.path)); (err == nil) != point.onDisk {
					t.Fatalf("folder after the crash: %v, want on disk = %v", err, point.onDisk)
				}

				a := New(f.store, f.dataDir)
				all := slices.Concat(target.parents, []string{target.path})

				for range 2 {
					mustRecover(t, a)

					if point.onDisk {
						f.checkCounts(t, 0, after)
						f.checkTree(t, all...)
					} else {
						f.checkCounts(t, 0, before)
						f.checkTree(t, target.parents...)
					}
				}

				item := mustCreate(t, a, f.space, id, parentID, target.name)
				if item.Name != filepath.Base(target.path) || item.Rev != after {
					t.Fatalf("resend = %+v, want %s at rev %d", item, target.path, after)
				}

				f.checkCounts(t, 0, after)
				f.checkTree(t, all...)
			})
		}
	}
}

var errBroken = errors.New("disk error")

func brokenApplier(t *testing.T, f fixture, space store.Space, id store.ID, name string) (*Applier, *hookedStore) {
	t.Helper()

	hooked := &hookedStore{Store: f.store, afterAdd: func() {}, createErr: errBroken}
	a := New(hooked, f.dataDir)

	if _, err := a.CreateFolder(context.Background(), space, id, space.RootItemID, name); !errors.Is(err, errBroken) {
		t.Fatalf("error = %v, want %v", err, errBroken)
	}

	return a, hooked
}

func TestRecoverRetriesAfterFailure(t *testing.T) {
	f := newFixture(t)
	id := store.NewID()
	a, hooked := brokenApplier(t, f, f.space, id, "A:b")

	ops, err := f.store.ListPendingOps(context.Background())
	if err != nil || len(ops) != 1 {
		t.Fatalf("pending ops = %+v, %v; want one", ops, err)
	}

	if err := a.Recover(context.Background()); !errors.Is(err, errBroken) {
		t.Fatalf("error = %v, want %v", err, errBroken)
	}

	f.checkCounts(t, 1, 0)

	hooked.createErr = nil

	mustRecover(t, a)
	f.checkCounts(t, 0, 1)
	f.checkTree(t, "A_b")

	want := store.Item{
		ID: id, SpaceID: f.space.ID, ParentID: &f.space.RootItemID, Name: "A_b", NameKey: "a_b", OriginalName: "A:b",
		Kind: store.ItemKindFolder, Rev: 1, CreatedAt: ops[0].CreatedAt,
	}
	if got, err := f.store.GetItem(context.Background(), f.space.ID, id); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("item = %+v, %v; want %+v", got, err, want)
	}
}

func TestCreateFolderRecoversWithoutRestart(t *testing.T) {
	for _, tc := range []struct {
		label string
		name  string
		want  error
	}{
		{"same request", "a:b", nil},
		{"same id, another name", "Other", ErrIDUsed},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newFixture(t)
			id := store.NewID()
			a, hooked := brokenApplier(t, f, f.space, id, "a:b")
			hooked.createErr = nil

			if _, err := a.CreateFolder(context.Background(), f.space, id, f.space.RootItemID, tc.name); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}

			f.checkCounts(t, 0, 1)
			f.checkTree(t, "a_b")
		})
	}
}

func TestCreateFolderLeavesOtherSpacesPending(t *testing.T) {
	f := newFixture(t)
	other := seedSpace(t, f.store, f.conn)
	a, hooked := brokenApplier(t, f, other, store.NewID(), "Elsewhere")
	hooked.createErr = nil

	mustCreate(t, a, f.space, store.NewID(), f.space.RootItemID, "Docs")
	f.checkCounts(t, 1, 1)
	f.checkTree(t, "Docs")

	mustRecover(t, a)
	f.checkCounts(t, 0, 1)

	f.space, f.files = other, filepath.Join(f.dataDir, "spaces", other.ID.String(), "files")
	f.checkCounts(t, 0, 1)
	f.checkTree(t, "Elsewhere")
}

func TestRecoverCancelsWhenPathIsNotFolder(t *testing.T) {
	for _, tc := range []struct {
		label string
		mode  fs.FileMode
		place func(path string) error
	}{
		{"file", 0, func(path string) error { return os.WriteFile(path, []byte("keep"), 0o600) }},
		{"symlink to a folder", fs.ModeSymlink, func(path string) error { return os.Symlink(".", path) }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newFixture(t)
			id := store.NewID()
			a, hooked := brokenApplier(t, f, f.space, id, "Docs")
			hooked.createErr = nil
			path := filepath.Join(f.files, "Docs")

			if err := errors.Join(os.Remove(path), tc.place(path)); err != nil {
				t.Fatal(err)
			}

			mustRecover(t, a)
			f.checkCounts(t, 0, 0)

			if info, err := os.Lstat(path); err != nil || info.Mode().Type() != tc.mode {
				t.Fatalf("entry = %v, %v; want type %v", info, err, tc.mode)
			}

			if used, err := f.store.ItemIDUsed(context.Background(), id); err != nil || used {
				t.Fatalf("item id used = %v, %v", used, err)
			}
		})
	}
}

func TestRecoverKeepsUnprocessableOp(t *testing.T) {
	for _, tc := range []struct {
		label   string
		kind    store.PendingOpKind
		payload string
	}{
		{"unknown kind", 99, "{}"},
		{"broken payload", store.PendingOpCreateFolder, "{"},
		{"missing parent", store.PendingOpCreateFolder, `{"name":"Docs"}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newFixture(t)
			a := New(f.store, f.dataDir)

			if err := f.store.AddPendingOp(context.Background(), store.PendingOp{
				ID: store.NewID(), SpaceID: f.space.ID, Kind: tc.kind, Payload: tc.payload, CreatedAt: time.UnixMilli(1),
			}); err != nil {
				t.Fatal(err)
			}

			if err := a.Recover(context.Background()); err == nil {
				t.Fatal("recovered")
			}

			_, err := a.CreateFolder(context.Background(), f.space, store.NewID(), f.space.RootItemID, "Docs")
			if err == nil || errors.Is(err, ErrParentNotFound) {
				t.Fatalf("error = %v, want a recovery failure", err)
			}

			f.checkEntries(t, 0)
			f.checkCounts(t, 1, 0)
		})
	}
}
