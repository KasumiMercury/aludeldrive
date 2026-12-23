package server

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	aludelv1 "github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1"
	"github.com/KasumiMercury/aludeldrive/server/gen/aludel/v1/aludelv1connect"
	"github.com/KasumiMercury/aludeldrive/server/internal/change"
	"github.com/KasumiMercury/aludeldrive/server/internal/names"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

const maxListChildrenLimit = 1000

type itemService struct {
	store   store.Store
	applier *change.Applier
}

func (s *itemService) GetItem(ctx context.Context, req *aludelv1.GetItemRequest) (*aludelv1.GetItemResponse, error) {
	space, err := requireSpace(ctx, s.store, req.GetSpaceId())
	if err != nil {
		return nil, err
	}

	item, err := s.findItem(ctx, space.ID, req.GetId())
	if err != nil {
		return nil, err
	}

	return &aludelv1.GetItemResponse{Item: itemMessage(item)}, nil
}

func (s *itemService) ListChildren(ctx context.Context, req *aludelv1.ListChildrenRequest) (*aludelv1.ListChildrenResponse, error) {
	space, err := requireSpace(ctx, s.store, req.GetSpaceId())
	if err != nil {
		return nil, err
	}

	limit := int(req.GetLimit())
	if limit < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "limit must not be negative")
	}

	if limit == 0 || limit > maxListChildrenLimit {
		limit = maxListChildrenLimit
	}

	parent, err := s.findItem(ctx, space.ID, req.GetParentId())
	if err != nil {
		return nil, err
	}

	if parent.Kind != store.ItemKindFolder {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the parent is not a folder")
	}

	items, err := s.store.ListChildren(ctx, space.ID, parent.ID, req.GetPageToken(), limit+1)
	if err != nil {
		slog.ErrorContext(ctx, "list children", "error", err)

		return nil, connect.NewError(connect.CodeInternal, "could not list the children")
	}

	next := ""

	if len(items) > limit {
		items = items[:limit]
		next = items[limit-1].NameKey
	}

	res := &aludelv1.ListChildrenResponse{Items: make([]*aludelv1.Item, 0, len(items)), NextPageToken: next}
	for _, item := range items {
		res.Items = append(res.Items, itemMessage(item))
	}

	return res, nil
}

func (s *itemService) CreateFolder(ctx context.Context, req *aludelv1.CreateFolderRequest) (*aludelv1.CreateFolderResponse, error) {
	space, err := requireSpace(ctx, s.store, req.GetSpaceId())
	if err != nil {
		return nil, err
	}

	if !space.Role.CanWrite() {
		return nil, connect.NewError(connect.CodePermissionDenied, "no write access to the space")
	}

	id, err := store.ParseID(req.GetId())
	if err != nil || !id.IsV7() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the item id must be a UUIDv7")
	}

	parentID, err := store.ParseID(req.GetParentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "invalid parent id")
	}

	item, err := s.applier.CreateFolder(ctx, space, id, parentID, req.GetName())
	if err != nil {
		return nil, createFolderError(ctx, err)
	}

	return &aludelv1.CreateFolderResponse{Item: itemMessage(item)}, nil
}

func createFolderError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, change.ErrParentNotFound):
		return connect.NewError(connect.CodeNotFound, "the parent was not found")
	case errors.Is(err, change.ErrNotFolder):
		return connect.NewError(connect.CodeInvalidArgument, "the parent is not a folder")
	case errors.Is(err, names.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, "the name is not allowed")
	case errors.Is(err, names.ErrTaken):
		return connect.NewError(connect.CodeAlreadyExists, "the name is already taken in the parent")
	case errors.Is(err, change.ErrIDUsed):
		return connect.NewError(connect.CodeAlreadyExists, "the item id is already used")
	case errors.Is(err, change.ErrOccupied):
		return connect.NewError(connect.CodeAlreadyExists, "an unregistered file or folder with the name exists on the server")
	default:
		slog.ErrorContext(ctx, "create folder", "error", err)

		return connect.NewError(connect.CodeInternal, "could not create the folder")
	}
}

var _ aludelv1connect.ItemServiceHandler = (*itemService)(nil)

func (s *itemService) findItem(ctx context.Context, spaceID store.ID, rawID string) (store.Item, error) {
	id, err := store.ParseID(rawID)
	if err != nil {
		return store.Item{}, connect.NewError(connect.CodeInvalidArgument, "invalid item id")
	}

	item, err := s.store.GetItem(ctx, spaceID, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Item{}, connect.NewError(connect.CodeNotFound, "item not found")
	}

	if err != nil {
		slog.ErrorContext(ctx, "get item", "error", err)

		return store.Item{}, connect.NewError(connect.CodeInternal, "could not get the item")
	}

	return item, nil
}

func itemMessage(i store.Item) *aludelv1.Item {
	parentID := ""
	if i.ParentID != nil {
		parentID = i.ParentID.String()
	}

	return &aludelv1.Item{
		Id:           i.ID.String(),
		SpaceId:      i.SpaceID.String(),
		ParentId:     parentID,
		Name:         i.Name,
		OriginalName: i.OriginalName,
		Kind:         itemKindMessage(i.Kind),
		Rev:          i.Rev,
		CreatedAt:    timestamppb.New(i.CreatedAt),
	}
}

func itemKindMessage(k store.ItemKind) aludelv1.ItemKind {
	switch k {
	case store.ItemKindFile:
		return aludelv1.ItemKind_ITEM_KIND_FILE
	case store.ItemKindFolder:
		return aludelv1.ItemKind_ITEM_KIND_FOLDER
	default:
		return aludelv1.ItemKind_ITEM_KIND_UNSPECIFIED
	}
}
