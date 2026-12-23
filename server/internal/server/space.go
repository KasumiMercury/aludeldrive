package server

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

type spaceService struct {
	store store.Store
}

func (s *spaceService) ListSpaces(ctx context.Context, _ *aludelv1.ListSpacesRequest) (*aludelv1.ListSpacesResponse, error) {
	session, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}

	spaces, err := s.store.ListSpaces(ctx, session.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "list spaces", "error", err)

		return nil, connect.NewError(connect.CodeInternal, "could not list the spaces")
	}

	res := &aludelv1.ListSpacesResponse{Spaces: make([]*aludelv1.Space, 0, len(spaces))}
	for _, space := range spaces {
		res.Spaces = append(res.Spaces, spaceMessage(space))
	}

	return res, nil
}

func (s *spaceService) GetSpace(ctx context.Context, req *aludelv1.GetSpaceRequest) (*aludelv1.GetSpaceResponse, error) {
	space, err := requireSpace(ctx, s.store, req.GetId())
	if err != nil {
		return nil, err
	}

	return &aludelv1.GetSpaceResponse{Space: spaceMessage(space)}, nil
}

var _ aludelv1connect.SpaceServiceHandler = (*spaceService)(nil)

func requireSpace(ctx context.Context, st store.Store, rawID string) (store.Space, error) {
	session, err := requireSession(ctx)
	if err != nil {
		return store.Space{}, err
	}

	id, err := store.ParseID(rawID)
	if err != nil {
		return store.Space{}, connect.NewError(connect.CodeInvalidArgument, "invalid space id")
	}

	space, err := st.GetSpace(ctx, session.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Space{}, connect.NewError(connect.CodePermissionDenied, "no access to the space")
	}

	if err != nil {
		slog.ErrorContext(ctx, "get space", "error", err)

		return store.Space{}, connect.NewError(connect.CodeInternal, "could not get the space")
	}

	return space, nil
}

func spaceMessage(s store.Space) *aludelv1.Space {
	return &aludelv1.Space{
		Id:           s.ID.String(),
		Name:         s.Name,
		RootItemId:   s.RootItemID.String(),
		Rev:          s.Rev,
		WindowsNames: windowsNamesMessage(s.WindowsNames),
	}
}

func windowsNamesMessage(w store.WindowsNames) aludelv1.WindowsNames {
	switch w {
	case store.WindowsNamesAllow:
		return aludelv1.WindowsNames_WINDOWS_NAMES_ALLOW
	case store.WindowsNamesRename:
		return aludelv1.WindowsNames_WINDOWS_NAMES_RENAME
	default:
		return aludelv1.WindowsNames_WINDOWS_NAMES_UNSPECIFIED
	}
}
