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
	ItemIDUsed(ctx context.Context, id ID) (bool, error)
	NameTaken(ctx context.Context, spaceID, parentID ID, nameKey string) (bool, error)
	AddPendingOp(ctx context.Context, op PendingOp) error
	ListPendingOps(ctx context.Context) ([]PendingOp, error)
	DeletePendingOp(ctx context.Context, opID ID) error
	CreateItem(ctx context.Context, opID ID, item Item) (Item, error)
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
	Role         Role
}

type WindowsNames int64

const (
	WindowsNamesAllow  WindowsNames = 0
	WindowsNamesRename WindowsNames = 1
)

type Role int64

const (
	RoleOwner  Role = 0
	RoleEditor Role = 1
	RoleViewer Role = 2
)

func (r Role) CanWrite() bool {
	return r == RoleOwner || r == RoleEditor
}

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

type PendingOp struct {
	ID        ID
	SpaceID   ID
	Kind      PendingOpKind
	Payload   string
	CreatedAt time.Time
}

type PendingOpKind int64

const PendingOpCreateFolder PendingOpKind = 0

type ID struct{ uuid.UUID }

func NewID() ID {
	return ID{UUID: uuid.NewV7()}
}

func ParseID(s string) (ID, error) {
	u, err := uuid.Parse(s)

	return ID{UUID: u}, err
}

func (id ID) IsV7() bool {
	return id.UUID[6]>>4 == 7 && id.UUID[8]>>6 == 2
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
