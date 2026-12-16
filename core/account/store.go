package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

// SchemaVersion is the version of the accounts file format.
const SchemaVersion = 1

// ErrNotFound is returned when an account ID does not exist in the store.
var ErrNotFound = errors.New("account: not found")

// ErrCorrupt is wrapped by errors returned when an accounts file is corrupt
// and had to be backed up and replaced with defaults.
var ErrCorrupt = errors.New("account: corrupt file")

// ErrUnsupportedSchema is wrapped by errors returned when an accounts file has
// a schema version newer than SchemaVersion.
var ErrUnsupportedSchema = errors.New("account: unsupported schema version")

// CorruptError reports that an accounts file could not be parsed, was backed
// up to BackupPath, and an empty default list was returned so the caller can
// continue and inform the user.
type CorruptError struct {
	Path       string
	BackupPath string
	Err        error
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("account file %s was corrupt (%v); backed up to %s and reset to defaults", e.Path, e.Err, e.BackupPath)
}

// Unwrap returns ErrCorrupt and the underlying parse error.
func (e *CorruptError) Unwrap() []error {
	return []error{ErrCorrupt, e.Err}
}

// UnsupportedSchemaError reports that an accounts file uses a schema version
// newer than SchemaVersion. The file is left untouched on disk.
type UnsupportedSchemaError struct {
	Path      string
	Found     int
	Supported int
}

func (e *UnsupportedSchemaError) Error() string {
	return fmt.Sprintf("account file %s has schema version %d, newer than supported version %d", e.Path, e.Found, e.Supported)
}

// Unwrap returns ErrUnsupportedSchema.
func (e *UnsupportedSchemaError) Unwrap() error {
	return ErrUnsupportedSchema
}

// storedAccount mirrors Account without AccessToken so secrets can never be
// written to disk even if Account's JSON tags were ever changed.
type storedAccount struct {
	ID        string    `json:"id"`
	Kind      Kind      `json:"kind"`
	Name      string    `json:"name"`
	UUID      string    `json:"uuid"`
	Owner     string    `json:"owner,omitempty"`
	OwnerName string    `json:"ownerName,omitempty"`
	XUID      string    `json:"xuid,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

func toStored(a Account) storedAccount {
	return storedAccount{
		ID:        a.ID,
		Kind:      a.Kind,
		Name:      a.Name,
		UUID:      a.UUID,
		Owner:     a.Owner,
		OwnerName: a.OwnerName,
		XUID:      a.XUID,
		ExpiresAt: a.ExpiresAt,
	}
}

func fromStored(s storedAccount) Account {
	return Account{
		ID:        s.ID,
		Kind:      s.Kind,
		Name:      s.Name,
		UUID:      s.UUID,
		Owner:     s.Owner,
		OwnerName: s.OwnerName,
		XUID:      s.XUID,
		ExpiresAt: s.ExpiresAt,
	}
}

type storeFile struct {
	Schema   int             `json:"schema"`
	Accounts []storedAccount `json:"accounts"`
}

// FileStore keeps accounts (without secrets) in a single JSON file written
// atomically via fsutil.WriteFileAtomic. It is safe for concurrent use.
type FileStore struct {
	mu   sync.Mutex
	path string
}

var _ Store = (*FileStore)(nil)

// NewFileStore returns a FileStore backed by path. It creates no directories
// or files until Save is called.
func NewFileStore(path string) (*FileStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("account: store path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("account: resolve store path: %w", err)
	}
	return &FileStore{path: abs}, nil
}

// List returns all saved accounts (with empty AccessToken), or an empty slice
// when the file does not exist.
func (f *FileStore) List(ctx context.Context) ([]Account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	stored, err := f.loadWithLock(ctx)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, nil
	}
	out := make([]Account, len(stored))
	for i, s := range stored {
		out[i] = fromStored(s)
	}
	return out, nil
}

// Save validates and stores a (excluding AccessToken) atomically.
func (f *FileStore) Save(ctx context.Context, a Account) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	normalized, err := normalizeAndValidate(a)
	if err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("account: create directory: %w", err)
	}
	lk, err := lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return fmt.Errorf("account: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)
	if err := ctx.Err(); err != nil {
		return err
	}

	list, err := f.loadLocked()
	if err != nil {
		return err
	}

	entry := toStored(normalized)
	updated := false
	for i := range list {
		if list[i].ID == entry.ID {
			list[i] = entry
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, entry)
	}
	return f.writeLocked(list)
}

// Delete removes the account with the given id, or returns ErrNotFound.
func (f *FileStore) Delete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if _, err := os.Stat(f.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("account: %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("account: stat %s: %w", f.path, err)
	}
	lk, err := lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return fmt.Errorf("account: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)
	if err := ctx.Err(); err != nil {
		return err
	}

	list, err := f.loadLocked()
	if err != nil {
		return err
	}
	idx := -1
	for i := range list {
		if list[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("account: %q: %w", id, ErrNotFound)
	}
	list = slices.Delete(list, idx, idx+1)
	return f.writeLocked(list)
}

// loadWithLock reads the store under a shared file lock when the file exists,
// upgrading to an exclusive lock before backing up a corrupt file.
func (f *FileStore) loadWithLock(ctx context.Context) ([]storedAccount, error) {
	if _, err := os.Stat(f.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("account: stat %s: %w", f.path, err)
	}

	lk, err := lockFile(ctx, f.path+".lock", false)
	if err != nil {
		return nil, fmt.Errorf("account: lock %s: %w", f.path, err)
	}
	data, readErr := os.ReadFile(f.path)
	unlockFile(lk)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("account: read %s: %w", f.path, readErr)
	}

	list, err := decodeAccounts(f.path, data)
	if err == nil {
		return list, nil
	}
	if errors.Is(err, ErrUnsupportedSchema) {
		return nil, err
	}

	lk, err = lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return nil, fmt.Errorf("account: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)
	return f.loadLocked()
}

func (f *FileStore) loadLocked() ([]storedAccount, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("account: read %s: %w", f.path, err)
	}

	list, err := decodeAccounts(f.path, data)
	if err != nil {
		if errors.Is(err, ErrUnsupportedSchema) {
			return nil, err
		}
		backupPath, backupErr := backupCorruptFile(f.path, data)
		ce := &CorruptError{
			Path:       f.path,
			BackupPath: backupPath,
			Err:        err,
		}
		if backupErr != nil {
			return nil, fmt.Errorf("account: %w (backup failed: %v)", ce, backupErr)
		}
		return nil, ce
	}
	return list, nil
}

func (f *FileStore) writeLocked(list []storedAccount) error {
	if list == nil {
		list = []storedAccount{}
	}
	doc := storeFile{
		Schema:   SchemaVersion,
		Accounts: list,
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("account: marshal: %w", err)
	}
	data = append(data, '\n')

	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("account: create directory: %w", err)
	}
	if err := fsutil.WriteFileAtomic(f.path, data, 0o600); err != nil {
		return fmt.Errorf("account: write %s: %w", f.path, err)
	}
	return nil
}

func decodeAccounts(path string, data []byte) ([]storedAccount, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("expected JSON object")
	}

	schema := 0
	if rawSchema, ok := obj["schema"]; ok {
		if err := json.Unmarshal(rawSchema, &schema); err != nil {
			return nil, fmt.Errorf("invalid schema field: %w", err)
		}
		if schema < 0 {
			return nil, fmt.Errorf("negative schema version %d", schema)
		}
	}
	if schema > SchemaVersion {
		return nil, &UnsupportedSchemaError{
			Path:      path,
			Found:     schema,
			Supported: SchemaVersion,
		}
	}

	for v := schema; v < SchemaVersion; v++ {
		if err := upgradeSchema(obj, v); err != nil {
			return nil, fmt.Errorf("upgrade schema %d->%d: %w", v, v+1, err)
		}
	}

	upgraded, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}

	var doc storeFile
	if err := json.Unmarshal(upgraded, &doc); err != nil {
		return nil, err
	}
	return doc.Accounts, nil
}

func upgradeSchema(obj map[string]json.RawMessage, from int) error {
	switch from {
	case 0:
		obj["schema"] = json.RawMessage("1")
		if _, ok := obj["accounts"]; !ok {
			obj["accounts"] = json.RawMessage("[]")
		}
		return nil
	default:
		return fmt.Errorf("no migrator for schema version %d", from)
	}
}

func normalizeAndValidate(a Account) (Account, error) {
	if strings.TrimSpace(a.ID) == "" {
		return Account{}, errors.New("account: id must not be empty")
	}
	switch a.Kind {
	case Offline:
		if err := ValidateOfflineName(a.Name); err != nil {
			return Account{}, err
		}
		if a.UUID == "" {
			a.UUID = OfflineUUID(a.Name)
		}
	case Microsoft:
		if strings.TrimSpace(a.Name) == "" {
			return Account{}, errors.New("account: microsoft account name must not be empty")
		}
		if strings.TrimSpace(a.UUID) == "" {
			return Account{}, errors.New("account: microsoft account uuid must not be empty")
		}
	default:
		return Account{}, fmt.Errorf("account: unsupported kind %q", a.Kind)
	}
	a.AccessToken = ""
	return a, nil
}

func backupCorruptFile(path string, data []byte) (string, error) {
	backupPath := path + ".bak"
	if err := fsutil.Rename(path, backupPath); err == nil {
		return backupPath, nil
	}
	if err := fsutil.WriteFileAtomic(backupPath, data, 0o600); err != nil {
		return backupPath, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return backupPath, err
	}
	return backupPath, nil
}
