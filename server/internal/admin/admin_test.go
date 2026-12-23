package admin

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type fakeStore struct {
	store.Store

	users []store.User
}

func (f fakeStore) ListUsers(context.Context) ([]store.User, error) {
	return f.users, nil
}

func TestUsersOverSocket(t *testing.T) {
	ctx := context.Background()

	dir, err := os.MkdirTemp("", "aludel")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "aludel.sock")

	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	stale.SetUnlinkOnClose(false)

	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}

	ln, err := Listen(ctx, path)
	if err != nil {
		t.Fatalf("stale socket was not replaced: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %v, %v", info, err)
	}

	want := store.User{ID: store.NewID(), Name: "owner", Identities: []store.Identity{{ProviderID: "github", Subject: "1", Display: "octocat"}}}
	srv := &http.Server{Handler: NewHandler(fakeStore{Store: nil, users: []store.User{want}}), ReadHeaderTimeout: time.Second}

	go func() { _ = srv.Serve(ln) }()

	defer func() { _ = srv.Close() }()

	users, err := Users(ctx, path)
	if err != nil || len(users) != 1 || users[0].ID != want.ID || users[0].Identities[0] != want.Identities[0] {
		t.Fatalf("users = %+v, %v", users, err)
	}

	if _, err := Listen(ctx, path); err == nil {
		t.Fatal("second server took over the socket")
	}
}

func TestListenKeepsOtherFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aludel.sock")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Listen(context.Background(), path); err == nil {
		t.Fatal("regular file was replaced")
	}
}
