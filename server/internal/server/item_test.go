package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/change"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/sqlite"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/storetest"
)

type failingItemStore struct {
	store.Store

	getErr  error
	listErr error
}

func (f failingItemStore) GetItem(ctx context.Context, spaceID, itemID store.ID) (store.Item, error) {
	if f.getErr != nil {
		return store.Item{}, f.getErr
	}

	return f.Store.GetItem(ctx, spaceID, itemID)
}

func (f failingItemStore) ListChildren(context.Context, store.ID, store.ID, string, int) ([]store.Item, error) {
	return nil, f.listErr
}

func newItemStore(t *testing.T) (*sqlite.Store, *sql.DB, storetest.Account) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "aludel.db")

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

	a, err := storetest.Seed(context.Background(), conn, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	return st, conn, a
}

func newItemClient(t *testing.T, st store.Store, applier *change.Applier, token string) (context.Context, aludelv1connect.ItemServiceClient) {
	t.Helper()

	ts := httptest.NewServer(NewHandler("1.2.3", st, applier))
	t.Cleanup(ts.Close)

	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set("Authorization", "Bearer "+token)

	return ctx, aludelv1connect.NewItemServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
}

func insertFile(t *testing.T, conn *sql.DB, a storetest.Account) store.ID {
	t.Helper()

	id := store.NewID()
	if _, err := conn.ExecContext(context.Background(),
		"INSERT INTO items (id, space_id, parent_id, name, name_key, original_name, kind, rev, created_at) VALUES (?, ?, ?, 'CON_', 'con_', 'CON', ?, 5, 1234)",
		id, a.SpaceID, a.RootItemID, store.ItemKindFile); err != nil {
		t.Fatal(err)
	}

	return id
}

func TestItemMessages(t *testing.T) {
	st, conn, a := newItemStore(t)
	file := insertFile(t, conn, a)
	ctx, client := newItemClient(t, st, nil, a.Token)

	want := &aludelv1.Item{
		Id:           file.String(),
		SpaceId:      a.SpaceID.String(),
		ParentId:     a.RootItemID.String(),
		Name:         "CON_",
		OriginalName: "CON",
		Kind:         aludelv1.ItemKind_ITEM_KIND_FILE,
		Rev:          5,
		CreatedAt:    timestamppb.New(time.UnixMilli(1234)),
	}

	got, err := client.GetItem(ctx, &aludelv1.GetItemRequest{SpaceId: a.SpaceID.String(), Id: file.String()})
	if err != nil || !proto.Equal(got.GetItem(), want) {
		t.Fatalf("item = %v, %v; want %v", got, err, want)
	}

	list, err := client.ListChildren(ctx, &aludelv1.ListChildrenRequest{SpaceId: a.SpaceID.String(), ParentId: a.RootItemID.String(), Limit: 0, PageToken: ""})
	if err != nil || !proto.Equal(list, &aludelv1.ListChildrenResponse{Items: []*aludelv1.Item{want}, NextPageToken: ""}) {
		t.Fatalf("children = %v, %v; want %v", list, err, want)
	}

	root, err := client.GetItem(ctx, &aludelv1.GetItemRequest{SpaceId: a.SpaceID.String(), Id: a.RootItemID.String()})
	if err != nil {
		t.Fatal(err)
	}

	if r := root.GetItem(); r.GetParentId() != "" || r.GetName() != "" || r.GetKind() != aludelv1.ItemKind_ITEM_KIND_FOLDER {
		t.Fatalf("root = %v", r)
	}
}

func TestItemErrors(t *testing.T) {
	st, conn, a := newItemStore(t)
	file := insertFile(t, conn, a).String()

	other, err := storetest.Seed(context.Background(), conn, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	space, root := a.SpaceID.String(), a.RootItemID.String()
	disk := errors.New("disk error")

	for _, tc := range []struct {
		name     string
		store    store.Store
		spaceID  string
		itemID   string
		limit    int32
		getCode  connect.Code
		listCode connect.Code
	}{
		{"malformed space id", st, "home", root, 0, connect.CodeInvalidArgument, connect.CodeInvalidArgument},
		{"space of another user", st, other.SpaceID.String(), other.RootItemID.String(), 0, connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"space checked before the item", st, other.SpaceID.String(), "bad", 0, connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"malformed item id", st, space, "bad", 0, connect.CodeInvalidArgument, connect.CodeInvalidArgument},
		{"missing item", st, space, store.NewID().String(), 0, connect.CodeNotFound, connect.CodeNotFound},
		{"item of another space", st, space, other.RootItemID.String(), 0, connect.CodeNotFound, connect.CodeNotFound},
		{"file as the parent", st, space, file, 0, 0, connect.CodeInvalidArgument},
		{"negative limit", st, space, root, -1, 0, connect.CodeInvalidArgument},
		{"get failure", failingItemStore{Store: st, getErr: disk, listErr: nil}, space, root, 0, connect.CodeInternal, connect.CodeInternal},
		{"list failure", failingItemStore{Store: st, getErr: nil, listErr: disk}, space, root, 0, 0, connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client := newItemClient(t, tc.store, nil, a.Token)

			_, getErr := client.GetItem(ctx, &aludelv1.GetItemRequest{SpaceId: tc.spaceID, Id: tc.itemID})
			checkCode(t, "GetItem", getErr, tc.getCode)

			_, listErr := client.ListChildren(ctx, &aludelv1.ListChildrenRequest{SpaceId: tc.spaceID, ParentId: tc.itemID, Limit: tc.limit, PageToken: ""})
			checkCode(t, "ListChildren", listErr, tc.listCode)
		})
	}
}

func checkCode(t *testing.T, method string, err error, want connect.Code) {
	t.Helper()

	if want == 0 {
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}

		return
	}

	if connect.CodeOf(err) != want || strings.Contains(err.Error(), "disk error") {
		t.Fatalf("%s error = %v, want code %v", method, err, want)
	}
}

func TestListChildrenPages(t *testing.T) {
	const total = 1001

	st, conn, a := newItemStore(t)
	if _, err := conn.ExecContext(context.Background(), `
		WITH RECURSIVE n (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i + 1 < ?)
		INSERT INTO items (id, space_id, parent_id, name, name_key, kind, rev, created_at)
		SELECT randomblob(16), ?, ?, printf('N%04d', i), printf('n%04d', i), 0, 1, 1 FROM n`,
		total, a.SpaceID, a.RootItemID); err != nil {
		t.Fatal(err)
	}

	ctx, client := newItemClient(t, st, nil, a.Token)

	for _, tc := range []struct {
		limit int32
		sizes []int
	}{
		{0, []int{1000, 1}},
		{5000, []int{1000, 1}},
		{1000, []int{1000, 1}},
		{400, []int{400, 400, 201}},
		{143, []int{143, 143, 143, 143, 143, 143, 143}},
	} {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			token, seen := "", 0

			for page, size := range tc.sizes {
				res, err := client.ListChildren(ctx, &aludelv1.ListChildrenRequest{
					SpaceId: a.SpaceID.String(), ParentId: a.RootItemID.String(), Limit: tc.limit, PageToken: token,
				})
				if err != nil {
					t.Fatal(err)
				}

				if len(res.GetItems()) != size {
					t.Fatalf("page %d has %d items, want %d", page, len(res.GetItems()), size)
				}

				for _, item := range res.GetItems() {
					if want := fmt.Sprintf("N%04d", seen); item.GetName() != want {
						t.Fatalf("item %d = %q, want %q", seen, item.GetName(), want)
					}

					seen++
				}

				token = res.GetNextPageToken()
				if last := page == len(tc.sizes)-1; (token == "") != last {
					t.Fatalf("page %d next token = %q", page, token)
				}
			}

			if seen != total {
				t.Fatalf("saw %d items, want %d", seen, total)
			}
		})
	}
}

func TestCreateFolder(t *testing.T) {
	st, _, a := newItemStore(t)
	ctx, client := newItemClient(t, st, change.New(st, t.TempDir()), a.Token)
	req := &aludelv1.CreateFolderRequest{
		SpaceId: a.SpaceID.String(), Id: store.NewID().String(), ParentId: a.RootItemID.String(), Name: "a:b",
	}

	created, err := client.CreateFolder(ctx, req)
	if err != nil {
		t.Fatal(err)
	}

	want := &aludelv1.Item{
		Id:           req.GetId(),
		SpaceId:      req.GetSpaceId(),
		ParentId:     req.GetParentId(),
		Name:         "a_b",
		OriginalName: "a:b",
		Kind:         aludelv1.ItemKind_ITEM_KIND_FOLDER,
		Rev:          1,
		CreatedAt:    created.GetItem().GetCreatedAt(),
	}
	if !proto.Equal(created.GetItem(), want) {
		t.Fatalf("created = %v, want %v", created.GetItem(), want)
	}

	if again, err := client.CreateFolder(ctx, req); err != nil || !proto.Equal(again, created) {
		t.Fatalf("resend = %v, %v; want %v", again, err, created)
	}

	got, err := client.GetItem(ctx, &aludelv1.GetItemRequest{SpaceId: req.GetSpaceId(), Id: req.GetId()})
	if err != nil || !proto.Equal(got.GetItem(), want) {
		t.Fatalf("item = %v, %v; want %v", got, err, want)
	}
}

func TestCreateFolderErrors(t *testing.T) {
	st, conn, a := newItemStore(t)
	file := insertFile(t, conn, a).String()

	viewer, err := storetest.Seed(context.Background(), conn, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := conn.ExecContext(context.Background(), "UPDATE space_members SET role = ? WHERE user_id = ?", store.RoleViewer, viewer.UserID); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "spaces", a.SpaceID.String(), "files", "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}

	blocked := filepath.Join(t.TempDir(), "disk error")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	applier := change.New(st, dataDir)
	space, root, id := a.SpaceID.String(), a.RootItemID.String(), store.NewID().String()

	for _, tc := range []struct {
		name    string
		applier *change.Applier
		token   string
		spaceID string
		id      string
		parent  string
		folder  string
		code    connect.Code
		message string
	}{
		{"malformed space id", applier, a.Token, "home", id, root, "x", connect.CodeInvalidArgument, "space id"},
		{"space of another user", applier, a.Token, viewer.SpaceID.String(), id, root, "x", connect.CodePermissionDenied, "no access"},
		{"viewer checked before the id", applier, viewer.Token, viewer.SpaceID.String(), "bad", viewer.RootItemID.String(), "x", connect.CodePermissionDenied, "write access"},
		{"malformed id", applier, a.Token, space, "bad", root, "x", connect.CodeInvalidArgument, "UUIDv7"},
		{"version 4 id", applier, a.Token, space, uuid.NewV4().String(), root, "x", connect.CodeInvalidArgument, "UUIDv7"},
		{"malformed parent id", applier, a.Token, space, id, "bad", "x", connect.CodeInvalidArgument, "parent id"},
		{"missing parent", applier, a.Token, space, id, store.NewID().String(), "x", connect.CodeNotFound, "parent"},
		{"file as the parent", applier, a.Token, space, id, file, "x", connect.CodeInvalidArgument, "not a folder"},
		{"invalid name", applier, a.Token, space, id, root, "a/b", connect.CodeInvalidArgument, "name is not allowed"},
		{"taken name", applier, a.Token, space, id, root, "con_", connect.CodeAlreadyExists, "already taken"},
		{"used id", applier, a.Token, space, file, root, "x", connect.CodeAlreadyExists, "id is already used"},
		{"occupied path", applier, a.Token, space, id, root, "occupied", connect.CodeAlreadyExists, "unregistered"},
		{"disk failure", change.New(st, blocked), a.Token, space, id, root, "x", connect.CodeInternal, "could not create"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client := newItemClient(t, st, tc.applier, tc.token)

			_, err := client.CreateFolder(ctx, &aludelv1.CreateFolderRequest{SpaceId: tc.spaceID, Id: tc.id, ParentId: tc.parent, Name: tc.folder})
			checkCode(t, "CreateFolder", err, tc.code)

			if !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), dataDir) {
				t.Fatalf("error = %v, want %q", err, tc.message)
			}
		})
	}
}
