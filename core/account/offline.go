package account

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
)

const (
	minPlayerNameLen = 3
	maxPlayerNameLen = 16
)

// ErrInvalidName is wrapped by errors returned when an offline player name
// violates Minecraft's naming rules (3-16 ASCII letters, digits, underscores).
var ErrInvalidName = errors.New("account: invalid player name")

// ValidateOfflineName checks whether name is a valid Minecraft player name:
// 3 to 16 characters consisting only of ASCII letters (a-z, A-Z), digits (0-9),
// and underscores (_).
func ValidateOfflineName(name string) error {
	if len(name) == 0 {
		return fmt.Errorf("%w: name is empty", ErrInvalidName)
	}
	if len(name) < minPlayerNameLen {
		return fmt.Errorf("%w: %q is too short (minimum %d characters)", ErrInvalidName, name, minPlayerNameLen)
	}
	if len(name) > maxPlayerNameLen {
		return fmt.Errorf("%w: %q is too long (maximum %d characters)", ErrInvalidName, name, maxPlayerNameLen)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !isPlayerNameByte(c) {
			return fmt.Errorf("%w: %q contains invalid character %q (only A-Z, a-z, 0-9, _ are allowed)", ErrInvalidName, name, c)
		}
	}
	return nil
}

func isPlayerNameByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// OfflineUUID returns Minecraft Java Edition's official offline-mode UUID for
// name: an RFC 4122 version 3 (MD5) UUID derived from "OfflinePlayer:" + name
// (reuse checklist A4, test T34).
func OfflineUUID(name string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = (sum[6] & 0x0f) | 0x30 // UUID version 3
	sum[8] = (sum[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// newOffline validates name and builds an offline Account with its official
// offline UUID and a deterministic stable ID ("offline:" + uuid).
func newOffline(name string) (Account, error) {
	if err := ValidateOfflineName(name); err != nil {
		return Account{}, err
	}
	uuid := OfflineUUID(name)
	return Account{
		ID:   "offline:" + uuid,
		Kind: Offline,
		Name: name,
		UUID: uuid,
	}, nil
}

// ErrOwnershipRequired is returned before any preparation or process start.
var ErrOwnershipRequired = errors.New("请在 MineGo 界面登录拥有 Minecraft: Java 版的微软账户并绑定离线玩家名")

// BindOffline reserves a name even after sign-out. Only a successful read
// of the original owner's session permits restoring its public record.
func (m *Manager) BindOffline(ctx context.Context, name, owner string) error {
	a, err := newOffline(name)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return err
	}
	profile, ok := m.owner(list, owner)
	if !ok {
		return ErrOwnershipRequired
	}
	a.Owner, a.OwnerName = owner, profile.Name
	key := m.key(a.ID)
	old, err := m.secrets.Get(key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return ErrCredentials
	}
	if old != "" && old != owner {
		return ErrOwnershipRequired
	}
	for _, entry := range list {
		if entry.ID == a.ID && entry.Owner != "" && entry.Owner != owner {
			return ErrOwnershipRequired
		}
	}
	if old == "" {
		if err := m.secrets.Set(key, owner); err != nil {
			return ErrCredentials
		}
	}
	return m.store.Save(ctx, a)
}

// RemoveOffline releases a name only if the displayed owner still matches
// the protected binding and has a verified local session.
func (m *Manager) RemoveOffline(ctx context.Context, name, owner string) error {
	expected, err := newOffline(name)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.Kind != Offline || a.ID != expected.ID || a.Name != name {
			continue
		}
		if a.Owner != owner || !m.bound(a) {
			return ErrOwnershipRequired
		}
		if _, ok := m.owner(list, owner); !ok {
			return fmt.Errorf("请先重新登录该玩家名所属的微软账户：%w", ErrOwnershipRequired)
		}
		// Keep the protected reservation until the public deletion succeeds.
		if err := m.store.Delete(ctx, expected.ID); err != nil {
			return err
		}
		if m.secrets.Delete(m.key(expected.ID)) != nil {
			return errors.Join(ErrCredentials, m.store.Save(context.WithoutCancel(ctx), a))
		}
		return nil
	}
	return ErrNotFound
}

func (m *Manager) owner(list []Account, id string) (Account, bool) {
	for _, a := range list {
		if a.ID == id && a.Kind == Microsoft {
			s, err := m.read(a)
			return s.Profile, err == nil
		}
	}
	return Account{}, false
}

// Derive the credential key from the validated name, never a file-supplied ID.
func (m *Manager) bound(a Account) bool {
	expected, err := newOffline(a.Name)
	if err != nil || a.ID != expected.ID || a.UUID != expected.UUID || a.Owner == "" || m.secrets == nil {
		return false
	}
	id, err := m.secrets.Get(m.key(expected.ID))
	return err == nil && id == a.Owner
}

// Player checks the selected identity locally for offline play. It never
// creates a binding from settings or refreshes an offline owner's token.
func (m *Manager) Player(ctx context.Context, id, name string) (Account, error) {
	if id != "" {
		return m.microsoft(ctx, id)
	}
	player, err := newOffline(name)
	if err != nil {
		return Account{}, fmt.Errorf("core: offline player: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return Account{}, err
	}
	for _, a := range list {
		if a.Kind == Offline && a.Name == name && m.bound(a) {
			if profile, ok := m.owner(list, a.Owner); ok {
				player.Owner, player.OwnerName = a.Owner, profile.Name
				return player, nil
			}
			if ValidateOfflineName(a.OwnerName) == nil {
				return Account{}, fmt.Errorf("需重新登录 %s 的微软账户：%w", a.OwnerName, ErrOwnershipRequired)
			}
		}
	}
	return Account{}, ErrOwnershipRequired
}
