package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/KasumiMercury/aludeldrive/server/internal/names"
	"github.com/KasumiMercury/aludeldrive/server/internal/store"
)

var (
	ErrIDUsed         = errors.New("item id already used")
	ErrParentNotFound = errors.New("parent not found")
	ErrNotFolder      = errors.New("parent is not a folder")
	ErrOccupied       = errors.New("path already exists on disk")
)

type Applier struct {
	store   store.Store
	dataDir string

	mu    sync.Mutex
	locks map[store.ID]*sync.Mutex
}

func New(st store.Store, dataDir string) *Applier {
	return &Applier{store: st, dataDir: dataDir, mu: sync.Mutex{}, locks: make(map[store.ID]*sync.Mutex)}
}

type createFolderPayload struct {
	ItemID       store.ID `json:"item_id"`
	ParentID     store.ID `json:"parent_id"`
	Name         string   `json:"name"`
	OriginalName string   `json:"original_name"`
}

func (a *Applier) CreateFolder(ctx context.Context, space store.Space, id, parentID store.ID, name string) (store.Item, error) {
	lock := a.spaceLock(space.ID)

	lock.Lock()
	defer lock.Unlock()

	if err := a.recoverSpace(ctx, space.ID); err != nil {
		return store.Item{}, fmt.Errorf("recover before creating the folder: %v", err)
	}

	existing, err := a.store.GetItem(ctx, space.ID, id)
	if err == nil && isResend(existing, parentID, name) {
		return existing, nil
	}

	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return store.Item{}, err
	}

	used, err := a.store.ItemIDUsed(ctx, id)
	if err != nil {
		return store.Item{}, err
	}

	if used {
		return store.Item{}, ErrIDUsed
	}

	parentPath, err := a.parentPath(ctx, space.ID, parentID)
	if err != nil {
		return store.Item{}, err
	}

	resolved, err := names.Resolve(name, space.WindowsNames, func(key string) (bool, error) {
		return a.store.NameTaken(ctx, space.ID, parentID, key)
	})
	if err != nil {
		return store.Item{}, fmt.Errorf("resolve name: %w", err)
	}

	return a.applyCreateFolder(ctx, filepath.Join(parentPath, resolved.Name),
		newFolder(space.ID, id, parentID, resolved, time.Now().Truncate(time.Millisecond)))
}

func newFolder(spaceID, id, parentID store.ID, resolved names.Resolved, createdAt time.Time) store.Item {
	return store.Item{
		ID:           id,
		SpaceID:      spaceID,
		ParentID:     &parentID,
		Name:         resolved.Name,
		NameKey:      resolved.Key,
		OriginalName: resolved.OriginalName,
		Kind:         store.ItemKindFolder,
		Rev:          0,
		CreatedAt:    createdAt,
	}
}

func (a *Applier) Recover(ctx context.Context) error {
	ops, err := a.store.ListPendingOps(ctx)
	if err != nil {
		return err
	}

	for _, op := range ops {
		lock := a.spaceLock(op.SpaceID)

		lock.Lock()

		err := a.recoverSpace(ctx, op.SpaceID)

		lock.Unlock()

		if err != nil {
			return err
		}
	}

	return nil
}

func (a *Applier) recoverSpace(ctx context.Context, spaceID store.ID) error {
	ops, err := a.store.ListPendingOps(ctx)
	if err != nil {
		return err
	}

	for _, op := range ops {
		if op.SpaceID != spaceID {
			continue
		}

		if err := a.recoverOp(ctx, op); err != nil {
			return fmt.Errorf("recover pending operation %s: %w", op.ID, err)
		}
	}

	return nil
}

func (a *Applier) recoverOp(ctx context.Context, op store.PendingOp) error {
	switch op.Kind {
	case store.PendingOpCreateFolder:
		return a.recoverCreateFolder(ctx, op)
	default:
		return fmt.Errorf("unknown kind %d", op.Kind)
	}
}

func (a *Applier) recoverCreateFolder(ctx context.Context, op store.PendingOp) error {
	var payload createFolderPayload
	if err := json.Unmarshal([]byte(op.Payload), &payload); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}

	parentPath, err := a.parentPath(ctx, op.SpaceID, payload.ParentID)
	if err != nil {
		return err
	}

	root, err := a.openFiles(op.SpaceID)
	if err != nil {
		return err
	}

	defer func() { _ = root.Close() }()

	path := filepath.Join(parentPath, payload.Name)

	info, err := root.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check path: %w", err)
	}

	if err != nil || !info.IsDir() {
		if err := a.store.DeletePendingOp(ctx, op.ID); err != nil {
			return err
		}

		slog.InfoContext(ctx, "recovered pending operation", "op", op.ID, "item", payload.ItemID, "result", "canceled")

		return nil
	}

	resolved := names.Resolved{Name: payload.Name, Key: names.Key(payload.Name), OriginalName: payload.OriginalName}
	if _, err := a.finishCreateFolder(ctx, root, path, op.ID,
		newFolder(op.SpaceID, payload.ItemID, payload.ParentID, resolved, op.CreatedAt)); err != nil {
		return err
	}

	slog.InfoContext(ctx, "recovered pending operation", "op", op.ID, "item", payload.ItemID, "result", "completed")

	return nil
}

func (a *Applier) spaceLock(spaceID store.ID) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()

	lock, ok := a.locks[spaceID]
	if !ok {
		lock = &sync.Mutex{}
		a.locks[spaceID] = lock
	}

	return lock
}

func isResend(existing store.Item, parentID store.ID, name string) bool {
	requested := existing.OriginalName
	if requested == "" {
		requested = existing.Name
	}

	return existing.Kind == store.ItemKindFolder &&
		existing.ParentID != nil && *existing.ParentID == parentID &&
		requested == name
}

func (a *Applier) parentPath(ctx context.Context, spaceID, parentID store.ID) (string, error) {
	item, err := a.store.GetItem(ctx, spaceID, parentID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrParentNotFound
	}

	if err != nil {
		return "", err
	}

	if item.Kind != store.ItemKindFolder {
		return "", ErrNotFolder
	}

	path := ""

	for item.ParentID != nil {
		path = filepath.Join(item.Name, path)

		item, err = a.store.GetItem(ctx, spaceID, *item.ParentID)
		if err != nil {
			return "", fmt.Errorf("get ancestor: %w", err)
		}
	}

	return path, nil
}

func (a *Applier) applyCreateFolder(ctx context.Context, path string, item store.Item) (store.Item, error) {
	root, err := a.openFiles(item.SpaceID)
	if err != nil {
		return store.Item{}, err
	}

	defer func() { _ = root.Close() }()

	if _, err := root.Lstat(path); err == nil {
		return store.Item{}, ErrOccupied
	} else if !errors.Is(err, fs.ErrNotExist) {
		return store.Item{}, fmt.Errorf("check path: %w", err)
	}

	payload, err := json.Marshal(createFolderPayload{
		ItemID:       item.ID,
		ParentID:     *item.ParentID,
		Name:         item.Name,
		OriginalName: item.OriginalName,
	})
	if err != nil {
		return store.Item{}, fmt.Errorf("encode pending operation: %w", err)
	}

	op := store.PendingOp{
		ID:        store.NewID(),
		SpaceID:   item.SpaceID,
		Kind:      store.PendingOpCreateFolder,
		Payload:   string(payload),
		CreatedAt: item.CreatedAt,
	}
	if err := a.store.AddPendingOp(ctx, op); err != nil {
		return store.Item{}, err
	}

	ctx = context.WithoutCancel(ctx)

	if err := root.Mkdir(path, 0o700); err != nil {
		return store.Item{}, errors.Join(fmt.Errorf("create folder: %w", err), a.store.DeletePendingOp(ctx, op.ID))
	}

	return a.finishCreateFolder(ctx, root, path, op.ID, item)
}

func (a *Applier) finishCreateFolder(ctx context.Context, root *os.Root, path string, opID store.ID, item store.Item) (store.Item, error) {
	if err := syncDir(root, filepath.Dir(path)); err != nil {
		return store.Item{}, err
	}

	return a.store.CreateItem(ctx, opID, item)
}

func (a *Applier) openFiles(spaceID store.ID) (*os.Root, error) {
	spacesDir := filepath.Join(a.dataDir, "spaces")
	spaceDir := filepath.Join(spacesDir, spaceID.String())
	dir := filepath.Join(spaceDir, "files")

	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create files directory: %w", err)
		}

		for _, parent := range []string{a.dataDir, spacesDir, spaceDir} {
			if err := syncPath(parent); err != nil {
				return nil, err
			}
		}

		root, err = os.OpenRoot(dir)
	}

	if err != nil {
		return nil, fmt.Errorf("open files directory: %w", err)
	}

	return root, nil
}

func syncPath(path string) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return fmt.Errorf("open parent folder: %w", err)
	}

	return errors.Join(syncDir(root, "."), root.Close())
}

func syncDir(root *os.Root, path string) error {
	dir, err := root.Open(path)
	if err != nil {
		return fmt.Errorf("open parent folder: %w", err)
	}

	if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
		return fmt.Errorf("sync parent folder: %w", err)
	}

	return nil
}
