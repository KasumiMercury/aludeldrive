package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

	return a.applyCreateFolder(ctx, filepath.Join(parentPath, resolved.Name), store.Item{
		ID:           id,
		SpaceID:      space.ID,
		ParentID:     &parentID,
		Name:         resolved.Name,
		NameKey:      resolved.Key,
		OriginalName: resolved.OriginalName,
		Kind:         store.ItemKindFolder,
		Rev:          0,
		CreatedAt:    time.Now().Truncate(time.Millisecond),
	})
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

	if err := syncDir(root, filepath.Dir(path)); err != nil {
		return store.Item{}, err
	}

	return a.store.CreateItem(ctx, op.ID, item)
}

func (a *Applier) openFiles(spaceID store.ID) (*os.Root, error) {
	dir := filepath.Join(a.dataDir, "spaces", spaceID.String(), "files")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create files directory: %w", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open files directory: %w", err)
	}

	return root, nil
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
