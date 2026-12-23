package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type fakeStore struct {
	store.Store

	session store.Session
	err     error
}

func (f fakeStore) FindSession(_ context.Context, token store.TokenHash, _ time.Time) (store.Session, error) {
	if f.err != nil {
		return store.Session{}, f.err
	}

	if token != store.HashToken("good") {
		return store.Session{}, store.ErrNotFound
	}

	return f.session, nil
}

func TestGetServerInfo(t *testing.T) {
	ts := httptest.NewServer(NewHandler("1.2.3", nil, nil))
	defer ts.Close()

	client := aludelv1connect.NewServerServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))

	res, err := client.GetServerInfo(context.Background(), &aludelv1.GetServerInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}

	if got := res.GetVersion(); got != "1.2.3" {
		t.Fatalf("version = %q, want %q", got, "1.2.3")
	}
}

func TestAuthentication(t *testing.T) {
	session := store.Session{UserID: store.NewID(), UserName: "owner", DeviceID: store.NewID(), DeviceName: "laptop"}
	broken := errors.New("disk error")

	for _, tc := range []struct {
		name   string
		header string
		err    error
		code   connect.Code
	}{
		{"no token", "", nil, connect.CodeUnauthenticated},
		{"other scheme", "Basic good", nil, connect.CodeUnauthenticated},
		{"empty token", "Bearer ", nil, connect.CodeUnauthenticated},
		{"unknown token", "Bearer bad", nil, connect.CodeUnauthenticated},
		{"store failure", "Bearer good", broken, connect.CodeInternal},
		{"valid", "Bearer good", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(NewHandler("1.2.3", fakeStore{Store: nil, session: session, err: tc.err}, nil))
			defer ts.Close()

			client := aludelv1connect.NewSessionServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))

			ctx, info := connect.NewClientContext(context.Background())
			if tc.header != "" {
				info.RequestHeader().Set("Authorization", tc.header)
			}

			res, err := client.WhoAmI(ctx, &aludelv1.WhoAmIRequest{})
			if tc.code != 0 {
				if connect.CodeOf(err) != tc.code {
					t.Fatalf("error = %v, want code %v", err, tc.code)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if res.GetUser().GetId() != session.UserID.String() || res.GetUser().GetName() != "owner" ||
				res.GetDevice().GetId() != session.DeviceID.String() || res.GetDevice().GetName() != "laptop" {
				t.Fatalf("response = %v", res)
			}
		})
	}
}

func TestUnknownPathNeedsToken(t *testing.T) {
	ts := httptest.NewServer(NewHandler("1.2.3", nil, nil))
	defer ts.Close()

	res, err := ts.Client().Get(ts.URL + "/files/x")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("status = %d, headers = %v", res.StatusCode, res.Header)
	}
}
