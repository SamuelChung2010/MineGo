// Package account authenticates Microsoft accounts with the OAuth device
// flow, Xbox Live, XSTS and Minecraft Services. Only a Java entitlement
// plus a profile establishes ownership. The system SecretStore holds the
// session and its verified profile. FileStore holds public metadata only.
// Each offline identity has a protected owner binding. Offline launches
// recheck that owner's local session without refreshing it.
// Skin and cape changes use only Minecraft Services. Skin avatars are derived
// from official Minecraft textures without sending session credentials.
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
	// Owner and OwnerName identify the Microsoft profile bound to an offline name.
	Owner     string `json:"owner,omitempty"`
	OwnerName string `json:"ownerName,omitempty"`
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
// Credential Manager, macOS Keychain, Secret Service). For binding creation,
// Get must distinguish missing entries ("", nil or ErrNotFound) from errors.
type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}
