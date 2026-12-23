package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/proto"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type fakeSpaceStore struct {
	fakeStore

	member   store.ID
	spaces   []store.Space
	spaceErr error
}

func (f fakeSpaceStore) ListSpaces(_ context.Context, userID store.ID) ([]store.Space, error) {
	if f.spaceErr != nil {
		return nil, f.spaceErr
	}

	if userID != f.member {
		return nil, nil
	}

	return f.spaces, nil
}

func (f fakeSpaceStore) GetSpace(_ context.Context, userID, spaceID store.ID) (store.Space, error) {
	if f.spaceErr != nil {
		return store.Space{}, f.spaceErr
	}

	for _, s := range f.spaces {
		if userID == f.member && s.ID == spaceID {
			return s, nil
		}
	}

	return store.Space{}, store.ErrNotFound
}

func newFakeSpaceStore(spaceErr error, spaces ...store.Space) fakeSpaceStore {
	session := store.Session{UserID: store.NewID(), UserName: "owner", DeviceID: store.NewID(), DeviceName: "laptop"}

	return fakeSpaceStore{
		fakeStore: fakeStore{Store: nil, session: session, err: nil},
		member:    session.UserID,
		spaces:    spaces,
		spaceErr:  spaceErr,
	}
}

func newSpaceClient(t *testing.T, st store.Store) (context.Context, aludelv1connect.SpaceServiceClient) {
	t.Helper()

	ts := httptest.NewServer(NewHandler("1.2.3", st, nil))
	t.Cleanup(ts.Close)

	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set("Authorization", "Bearer good")

	return ctx, aludelv1connect.NewSpaceServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
}

func TestListSpaces(t *testing.T) {
	spaces := []store.Space{
		{ID: store.NewID(), Name: "allow", RootItemID: store.NewID(), Rev: 3, WindowsNames: store.WindowsNamesAllow, Role: store.RoleOwner},
		{ID: store.NewID(), Name: "rename", RootItemID: store.NewID(), Rev: 0, WindowsNames: store.WindowsNamesRename, Role: store.RoleOwner},
		{ID: store.NewID(), Name: "unknown", RootItemID: store.NewID(), Rev: 1, WindowsNames: 9, Role: store.RoleOwner},
	}
	ctx, client := newSpaceClient(t, newFakeSpaceStore(nil, spaces...))

	got, err := client.ListSpaces(ctx, &aludelv1.ListSpacesRequest{})
	if err != nil {
		t.Fatal(err)
	}

	want := &aludelv1.ListSpacesResponse{Spaces: []*aludelv1.Space{
		{Id: spaces[0].ID.String(), Name: "allow", RootItemId: spaces[0].RootItemID.String(), Rev: 3, WindowsNames: aludelv1.WindowsNames_WINDOWS_NAMES_ALLOW},
		{Id: spaces[1].ID.String(), Name: "rename", RootItemId: spaces[1].RootItemID.String(), Rev: 0, WindowsNames: aludelv1.WindowsNames_WINDOWS_NAMES_RENAME},
		{Id: spaces[2].ID.String(), Name: "unknown", RootItemId: spaces[2].RootItemID.String(), Rev: 1, WindowsNames: aludelv1.WindowsNames_WINDOWS_NAMES_UNSPECIFIED},
	}}
	if !proto.Equal(got, want) {
		t.Fatalf("response = %v, want %v", got, want)
	}
}

func TestListSpacesStoreFailure(t *testing.T) {
	ctx, client := newSpaceClient(t, newFakeSpaceStore(errors.New("disk error")))

	_, err := client.ListSpaces(ctx, &aludelv1.ListSpacesRequest{})
	if connect.CodeOf(err) != connect.CodeInternal || strings.Contains(err.Error(), "disk error") {
		t.Fatalf("error = %v", err)
	}
}

func TestGetSpace(t *testing.T) {
	space := store.Space{ID: store.NewID(), Name: "home", RootItemID: store.NewID(), Rev: 7, WindowsNames: store.WindowsNamesRename, Role: store.RoleOwner}

	for _, tc := range []struct {
		name string
		id   string
		err  error
		code connect.Code
	}{
		{"valid", space.ID.String(), nil, 0},
		{"empty id", "", nil, connect.CodeInvalidArgument},
		{"malformed id", "home", nil, connect.CodeInvalidArgument},
		{"not found", store.NewID().String(), nil, connect.CodePermissionDenied},
		{"store failure", space.ID.String(), errors.New("disk error"), connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client := newSpaceClient(t, newFakeSpaceStore(tc.err, space))

			got, err := client.GetSpace(ctx, &aludelv1.GetSpaceRequest{Id: tc.id})
			if tc.code != 0 {
				if connect.CodeOf(err) != tc.code || strings.Contains(err.Error(), "disk error") {
					t.Fatalf("error = %v, want code %v", err, tc.code)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			want := &aludelv1.GetSpaceResponse{Space: &aludelv1.Space{
				Id:           space.ID.String(),
				Name:         "home",
				RootItemId:   space.RootItemID.String(),
				Rev:          7,
				WindowsNames: aludelv1.WindowsNames_WINDOWS_NAMES_RENAME,
			}}
			if !proto.Equal(got, want) {
				t.Fatalf("response = %v, want %v", got, want)
			}
		})
	}
}
