// Package account holds the player identities MineGo launches with.
//
// Alpha ships offline accounts. Microsoft accounts (device code flow first,
// authorization code + PKCE as fallback, typed errors for "app not
// permitted", "does not own Minecraft", "invalid refresh token" and XErr
// codes: T07/T08, reuse checklist B9, C4) need an Azure app approved for the
// Minecraft API before they can work (docs/ROADMAP.md, blocked items).
//
// Tokens are secrets: they are never logged, never written to settings
// files, and are kept in the system credential store through SecretStore,
// which the app implements (internal/mygoadapter) so Core stays free of the
// UI framework.
//
// Owner: shared types. Offline accounts and the store: task "stores:
// settings, instances and accounts".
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
