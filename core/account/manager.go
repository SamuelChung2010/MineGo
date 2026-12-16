package account

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ErrCredentials means the system credential store could not be accessed.
var ErrCredentials = errors.New("无法访问系统凭据库，请解锁凭据库或重新登录")

// Manager serializes changes across public metadata and the protected
// session. Never trust a verified flag or expiry edited in accounts.json.
type Manager struct {
	mu      sync.Mutex
	store   Store
	secrets SecretStore
	auth    authClient
}

// NewManager binds this launcher instance to its own authentication client.
func NewManager(store Store, secrets SecretStore, client *http.Client, clientID string, now func() time.Time) *Manager {
	return &Manager{store: store, secrets: secrets, auth: authClient{client, clientID, now, waitForPoll}}
}

type session struct {
	Profile         Account
	Refresh, Access string
}

func (m *Manager) key(id string) string { return m.auth.clientID + "/" + id }

// An editable metadata ID must never address a different credential or chunk.
func validProfileKey(a Account) bool {
	u := a.UUID
	if a.Kind != Microsoft || a.ID != "msa:"+u || len(u) != 36 || u[8] != '-' || u[13] != '-' || u[18] != '-' || u[23] != '-' {
		return false
	}
	raw, err := hex.DecodeString(strings.ReplaceAll(u, "-", ""))
	return err == nil && len(raw) == 16
}

func (m *Manager) read(a Account) (session, error) {
	var s session
	if m.secrets == nil || m.auth.clientID == "" || !validProfileKey(a) {
		return s, ErrCredentials
	}
	raw, err := m.secrets.Get(m.key(a.ID))
	if err != nil || json.Unmarshal([]byte(raw), &s) != nil ||
		s.Profile.ID != a.ID || s.Profile.UUID != a.UUID || s.Profile.Kind != Microsoft ||
		!s.Profile.Verified || s.Refresh == "" || s.Access == "" {
		return session{}, ErrCredentials
	}
	return s, nil
}

// List returns profiles without credentials. Missing secrets never unlock
// offline play. Keep stale metadata visible so the user can remove it.
func (m *Manager) List(ctx context.Context) ([]Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i, a := range list {
		list[i].Verified = false
		list[i].AccessToken = ""
		if a.Kind == Offline {
			if m.bound(a) {
				if profile, ok := m.owner(list, a.Owner); ok {
					list[i].Verified = true
					list[i].OwnerName = profile.Name
				}
			}
			continue
		}
		if s, err := m.read(a); err == nil {
			list[i] = s.Profile
		}
	}
	return list, ctx.Err()
}

// Login presents the user code once, then polls until approval or cancellation.
func (m *Manager) Login(ctx context.Context, show func(DeviceCode)) error {
	if show == nil {
		return errors.New("缺少设备代码显示回调")
	}
	ms, err := m.auth.device(ctx, show)
	if err != nil {
		return err
	}
	player, err := m.auth.exchange(ctx, ms)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.save(ctx, player, ms.Refresh)
}

func (m *Manager) save(ctx context.Context, player Account, refresh string) error {
	if m.secrets == nil {
		return ErrCredentials
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s := session{Profile: player, Refresh: refresh, Access: player.AccessToken}
	s.Profile.AccessToken = ""
	raw, err := json.Marshal(s)
	if err != nil {
		return ErrCredentials
	}
	key := m.key(player.ID)
	if m.secrets.Set(key, string(raw)) != nil {
		return ErrCredentials
	}
	if err := m.store.Save(ctx, s.Profile); err != nil {
		if m.secrets.Delete(key) != nil {
			return errors.Join(err, ErrCredentials)
		}
		return err
	}
	return nil
}

// Remove revokes local use before deleting the public metadata.
func (m *Manager) Remove(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.ID != id {
			continue
		}
		if validProfileKey(a) && (m.secrets == nil || m.secrets.Delete(m.key(id)) != nil) {
			return ErrCredentials
		}
		return m.store.Delete(ctx, id)
	}
	return ErrNotFound
}

func (m *Manager) microsoft(ctx context.Context, id string) (Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.List(ctx)
	if err != nil {
		return Account{}, err
	}
	for _, a := range list {
		if a.ID != id || a.Kind != Microsoft {
			continue
		}
		s, err := m.read(a)
		if err != nil {
			return Account{}, err
		}
		if s.Profile.ExpiresAt.After(m.auth.now().Add(time.Minute)) {
			s.Profile.AccessToken = s.Access
			return s.Profile, nil
		}
		ms, err := m.auth.refresh(ctx, s.Refresh)
		var player Account
		if err == nil {
			player, err = m.auth.exchange(ctx, ms)
			if err == nil && player.ID != id {
				err = ErrInvalidRefresh
			}
		}
		if err != nil {
			// Definitive revocation invalidates offline use too. Network failures do not.
			if errors.Is(err, ErrNotOwned) || errors.Is(err, ErrNoProfile) || errors.Is(err, ErrInvalidRefresh) {
				if m.secrets.Delete(m.key(id)) != nil {
					return Account{}, errors.Join(err, ErrCredentials)
				}
			}
			return Account{}, err
		}
		if err := m.save(ctx, player, ms.Refresh); err != nil {
			return Account{}, err
		}
		return player, nil
	}
	return Account{}, fmt.Errorf("未找到所选微软账户，请重新登录：%w", ErrNotFound)
}
