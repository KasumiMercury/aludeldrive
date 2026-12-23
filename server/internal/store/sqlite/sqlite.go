package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/KasumiMercury/aludeldrive/server/internal/store"
	"github.com/KasumiMercury/aludeldrive/server/internal/store/sqlite/db"
)

type Store struct {
	db      *sql.DB
	queries *db.Queries
}

var _ store.Store = (*Store)(nil)

func Open(path string) (*Store, error) {
	if err := prepareSchema(path); err != nil {
		return nil, err
	}

	conn, err := openDB(path)
	if err != nil {
		return nil, err
	}

	return &Store{db: conn, queries: db.New(conn)}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) FindSession(ctx context.Context, token store.TokenHash, now time.Time) (store.Session, error) {
	row, err := s.queries.FindSession(ctx, db.FindSessionParams{TokenHash: token, ExpiresAt: now.UnixMilli()})
	if errors.Is(err, sql.ErrNoRows) {
		return store.Session{}, store.ErrNotFound
	}

	if err != nil {
		return store.Session{}, fmt.Errorf("find session: %w", err)
	}

	return store.Session(row), nil
}

func (s *Store) ListUsers(ctx context.Context) ([]store.User, error) {
	rows, err := s.queries.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}

	identities, err := s.queries.ListIdentities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}

	byUser := make(map[store.ID][]store.Identity)
	for _, i := range identities {
		byUser[i.UserID] = append(byUser[i.UserID], store.Identity{
			ProviderID: i.ProviderID,
			Subject:    i.Subject,
			Display:    i.Display.String,
		})
	}

	users := make([]store.User, 0, len(rows))
	for _, r := range rows {
		users = append(users, store.User{ID: r.ID, Name: r.Name, Identities: byUser[r.ID]})
	}

	return users, nil
}

func (s *Store) ListSpaces(ctx context.Context, userID store.ID) ([]store.Space, error) {
	rows, err := s.queries.ListSpaces(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list spaces: %w", err)
	}

	spaces := make([]store.Space, 0, len(rows))
	for _, row := range rows {
		spaces = append(spaces, store.Space(row))
	}

	return spaces, nil
}

func (s *Store) GetSpace(ctx context.Context, userID, spaceID store.ID) (store.Space, error) {
	row, err := s.queries.GetSpace(ctx, db.GetSpaceParams{UserID: userID, ID: spaceID})
	if errors.Is(err, sql.ErrNoRows) {
		return store.Space{}, store.ErrNotFound
	}

	if err != nil {
		return store.Space{}, fmt.Errorf("get space: %w", err)
	}

	return store.Space(row), nil
}

func (s *Store) GetItem(ctx context.Context, spaceID, itemID store.ID) (store.Item, error) {
	row, err := s.queries.GetItem(ctx, db.GetItemParams{SpaceID: spaceID, ID: itemID})
	if errors.Is(err, sql.ErrNoRows) {
		return store.Item{}, store.ErrNotFound
	}

	if err != nil {
		return store.Item{}, fmt.Errorf("get item: %w", err)
	}

	return itemFromRow(row), nil
}

func (s *Store) ListChildren(ctx context.Context, spaceID, parentID store.ID, afterNameKey string, limit int) ([]store.Item, error) {
	rows, err := s.queries.ListChildren(ctx, db.ListChildrenParams{
		SpaceID:  spaceID,
		ParentID: &parentID,
		NameKey:  sql.NullString{String: afterNameKey, Valid: true},
		Limit:    int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("list children: %w", err)
	}

	items := make([]store.Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, itemFromRow(db.GetItemRow(row)))
	}

	return items, nil
}

func (s *Store) ItemIDUsed(ctx context.Context, id store.ID) (bool, error) {
	count, err := s.queries.CountItemsByID(ctx, id)
	if err != nil {
		return false, fmt.Errorf("look up item id: %w", err)
	}

	return count > 0, nil
}

func (s *Store) NameTaken(ctx context.Context, spaceID, parentID store.ID, nameKey string) (bool, error) {
	count, err := s.queries.CountItemsByNameKey(ctx, db.CountItemsByNameKeyParams{
		SpaceID:  spaceID,
		ParentID: &parentID,
		NameKey:  sql.NullString{String: nameKey, Valid: true},
	})
	if err != nil {
		return false, fmt.Errorf("look up name: %w", err)
	}

	return count > 0, nil
}

func (s *Store) AddPendingOp(ctx context.Context, op store.PendingOp) error {
	if err := s.queries.AddPendingOp(ctx, db.AddPendingOpParams{
		ID:        op.ID,
		SpaceID:   op.SpaceID,
		Kind:      op.Kind,
		Payload:   op.Payload,
		CreatedAt: op.CreatedAt.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("add pending operation: %w", err)
	}

	return nil
}

func (s *Store) ListPendingOps(ctx context.Context) ([]store.PendingOp, error) {
	rows, err := s.queries.ListPendingOps(ctx)
	if err != nil {
		return nil, fmt.Errorf("list pending operations: %w", err)
	}

	ops := make([]store.PendingOp, 0, len(rows))
	for _, r := range rows {
		ops = append(ops, store.PendingOp{
			ID:        r.ID,
			SpaceID:   r.SpaceID,
			Kind:      r.Kind,
			Payload:   r.Payload,
			CreatedAt: time.UnixMilli(r.CreatedAt),
		})
	}

	return ops, nil
}

func (s *Store) DeletePendingOp(ctx context.Context, opID store.ID) error {
	if err := s.queries.DeletePendingOp(ctx, opID); err != nil {
		return fmt.Errorf("delete pending operation: %w", err)
	}

	return nil
}

func (s *Store) CreateItem(ctx context.Context, opID store.ID, item store.Item) (store.Item, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return store.Item{}, fmt.Errorf("create item: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	queries := s.queries.WithTx(tx)

	if err := queries.AdvanceSpaceRev(ctx, item.SpaceID); err != nil {
		return store.Item{}, fmt.Errorf("advance space rev: %w", err)
	}

	item.Rev, err = queries.GetSpaceRev(ctx, item.SpaceID)
	if err != nil {
		return store.Item{}, fmt.Errorf("get space rev: %w", err)
	}

	if err := queries.CreateItem(ctx, db.CreateItemParams{
		ID:           item.ID,
		SpaceID:      item.SpaceID,
		ParentID:     item.ParentID,
		Name:         item.Name,
		NameKey:      sql.NullString{String: item.NameKey, Valid: true},
		OriginalName: sql.NullString{String: item.OriginalName, Valid: item.OriginalName != ""},
		Kind:         item.Kind,
		Rev:          item.Rev,
		CreatedAt:    item.CreatedAt.UnixMilli(),
	}); err != nil {
		return store.Item{}, fmt.Errorf("insert item: %w", err)
	}

	if err := queries.DeletePendingOp(ctx, opID); err != nil {
		return store.Item{}, fmt.Errorf("delete pending operation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return store.Item{}, fmt.Errorf("create item: %w", err)
	}

	return item, nil
}

func itemFromRow(row db.GetItemRow) store.Item {
	return store.Item{
		ID:           row.ID,
		SpaceID:      row.SpaceID,
		ParentID:     row.ParentID,
		Name:         row.Name,
		NameKey:      row.NameKey.String,
		OriginalName: row.OriginalName.String,
		Kind:         row.Kind,
		Rev:          row.Rev,
		CreatedAt:    time.UnixMilli(row.CreatedAt),
	}
}

func openDB(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	f, err := os.OpenFile(abs, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	dsn := "file:" + url.PathEscape(abs) +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	return conn, nil
}
