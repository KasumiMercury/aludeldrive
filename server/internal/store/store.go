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

type ID struct{ uuid.UUID }

func NewID() ID {
	return ID{UUID: uuid.NewV7()}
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
