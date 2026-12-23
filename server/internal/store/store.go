package store

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
	"uuid"
)

var ErrNotFound = errors.New("not found")

type Store interface {
	FindSession(ctx context.Context, token TokenHash, now time.Time) (Session, error)
	ListUsers(ctx context.Context) ([]User, error)
	ListSpaces(ctx context.Context, userID ID) ([]Space, error)
	GetSpace(ctx context.Context, userID, spaceID ID) (Space, error)
	GetItem(ctx context.Context, spaceID, itemID ID) (Item, error)
	ListChildren(ctx context.Context, spaceID, parentID ID, afterNameKey string, limit int) ([]Item, error)
}

type Session struct {
	UserID     ID
	UserName   string
	DeviceID   ID
	DeviceName string
}

type User struct {
	ID         ID         `json:"id"`
	Name       string     `json:"name"`
	Identities []Identity `json:"identities"`
}

type Identity struct {
	ProviderID string `json:"provider_id"`
	Subject    string `json:"subject"`
	Display    string `json:"display"`
}

type Space struct {
	ID           ID
	Name         string
	RootItemID   ID
	Rev          int64
	WindowsNames WindowsNames
}

type WindowsNames int64

const (
	WindowsNamesAllow  WindowsNames = 0
	WindowsNamesRename WindowsNames = 1
)

type Item struct {
	ID           ID
	SpaceID      ID
	ParentID     *ID
	Name         string
	NameKey      string
	OriginalName string
	Kind         ItemKind
	Rev          int64
	CreatedAt    time.Time
}

type ItemKind int64

const (
	ItemKindFile   ItemKind = 0
	ItemKindFolder ItemKind = 1
)

type ID struct{ uuid.UUID }

func NewID() ID {
	return ID{UUID: uuid.NewV7()}
}

func ParseID(s string) (ID, error) {
	u, err := uuid.Parse(s)

	return ID{UUID: u}, err
}

func (id ID) Value() (driver.Value, error) {
	return id.UUID[:], nil
}

func (id *ID) Scan(src any) error {
	return scanBytes(id.UUID[:], src)
}

type TokenHash [sha256.Size]byte

func HashToken(token string) TokenHash {
	return sha256.Sum256([]byte(token))
}

func (h TokenHash) Value() (driver.Value, error) {
	return h[:], nil
}

func (h *TokenHash) Scan(src any) error {
	return scanBytes(h[:], src)
}

func scanBytes(dst []byte, src any) error {
	b, ok := src.([]byte)
	if !ok || len(b) != len(dst) {
		return fmt.Errorf("want %d bytes, got %T of length %d", len(dst), src, len(b))
	}

	copy(dst, b)

	return nil
}
