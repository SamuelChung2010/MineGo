// Package account authenticates Microsoft accounts with the OAuth device
// flow, Xbox Live, XSTS and Minecraft Services. Only a Java entitlement
// plus a profile establishes ownership. The system SecretStore holds the
// session and its verified profile. FileStore holds public metadata only.
package account

import (
	"context"
	"time"
)

// Kind is the type of an account.
type Kind string

// Account kinds.
const (
	Offline   Kind = "offline"
	Microsoft Kind = "microsoft"
)

// Account is a player identity.
type Account struct {
	// ID is MineGo's stable key for the account.
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	// Name is the player name shown in game.
	Name string `json:"name"`
	// UUID is the profile UUID with dashes; offline accounts use the
	// offline UUID of Name (reuse checklist A4).
	UUID string `json:"uuid"`
	// XUID is the Xbox user ID of Microsoft accounts.
	XUID string `json:"xuid,omitempty"`
	// Verified is derived from the protected session, never from accounts.json.
	Verified bool `json:"verified,omitempty"`
	// AccessToken is loaded from the SecretStore when launching; it is
	// never serialized.
	AccessToken string    `json:"-"`
	ExpiresAt   time.Time `json:"expiresAt,omitzero"`
}

// Store keeps accounts (without their secrets).
type Store interface {
	List(ctx context.Context) ([]Account, error)
	Save(ctx context.Context, a Account) error
	Delete(ctx context.Context, id string) error
}

// SecretStore keeps secrets in the system's credential store (Windows
// Credential Manager, macOS Keychain, Secret Service).
type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}
