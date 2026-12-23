package server

import (
	"context"
	"net/http"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/auth"
	"github.com/KasumiMercury/aludeldrive/server/internal/change"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

func NewHandler(version string, st store.Store, applier *change.Applier) http.Handler {
	srv := connect.NewServer()
	aludelv1connect.RegisterServerServiceHandler(srv, &serverService{version: version})
	aludelv1connect.RegisterSessionServiceHandler(srv, sessionService{})
	aludelv1connect.RegisterSpaceServiceHandler(srv, &spaceService{store: st})
	aludelv1connect.RegisterItemServiceHandler(srv, &itemService{store: st, applier: applier})

	mux := http.NewServeMux()
	connecthttp.Mount(mux, srv)

	return auth.Require(st, mux, aludelv1connect.ServerServiceGetServerInfoProcedure)
}

type serverService struct {
	version string
}

func (s *serverService) GetServerInfo(context.Context, *aludelv1.GetServerInfoRequest) (*aludelv1.GetServerInfoResponse, error) {
	return &aludelv1.GetServerInfoResponse{Version: s.version}, nil
}

var _ aludelv1connect.ServerServiceHandler = (*serverService)(nil)

type sessionService struct{}

func (sessionService) WhoAmI(ctx context.Context, _ *aludelv1.WhoAmIRequest) (*aludelv1.WhoAmIResponse, error) {
	s, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}

	return &aludelv1.WhoAmIResponse{
		User:   &aludelv1.User{Id: s.UserID.String(), Name: s.UserName},
		Device: &aludelv1.Device{Id: s.DeviceID.String(), Name: s.DeviceName},
	}, nil
}

var _ aludelv1connect.SessionServiceHandler = sessionService{}

func requireSession(ctx context.Context) (store.Session, error) {
	s, ok := auth.SessionFromContext(ctx)
	if !ok {
		return store.Session{}, connect.NewError(connect.CodeUnauthenticated, "no session")
	}

	return s, nil
}
