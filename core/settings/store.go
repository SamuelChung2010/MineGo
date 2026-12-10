package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/netx"
)

// DefaultDownloadSource is the default download source when none is configured.
const DefaultDownloadSource = "official"

// ErrCorrupt is wrapped by errors returned when a settings file is corrupt and
// had to be backed up and replaced with defaults.
var ErrCorrupt = errors.New("settings: corrupt file")

// ErrUnsupportedSchema is wrapped by errors returned when a settings file has
// a schema version newer than this build supports.
var ErrUnsupportedSchema = errors.New("settings: unsupported schema version")

// CorruptError reports that a settings file could not be parsed, was backed up
// to BackupPath, and default settings were returned so the caller can continue
// and show a message to the user.
type CorruptError struct {
	Path       string
	BackupPath string
	Err        error
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("settings file %s was corrupt (%v); backed up to %s and reset to defaults", e.Path, e.Err, e.BackupPath)
}

// Unwrap returns ErrCorrupt and the underlying parse error so callers can match
// with errors.Is.
func (e *CorruptError) Unwrap() []error {
	return []error{ErrCorrupt, e.Err}
}

// UnsupportedSchemaError reports that a settings file uses a newer schema
// version than SchemaVersion. The file is left untouched on disk.
type UnsupportedSchemaError struct {
	Path      string
	Found     int
	Supported int
}

func (e *UnsupportedSchemaError) Error() string {
	return fmt.Sprintf("settings file %s has schema version %d, newer than supported version %d", e.Path, e.Found, e.Supported)
}

// Unwrap returns ErrUnsupportedSchema.
func (e *UnsupportedSchemaError) Unwrap() error {
	return ErrUnsupportedSchema
}

// Defaults returns the default global settings.
func Defaults() Settings {
	return Settings{
		Schema:         SchemaVersion,
		DownloadSource: DefaultDownloadSource,
		Network: netx.Config{
			ProxyMode: netx.ProxySystem,
		},
	}
}

// FileStore stores Settings as a single JSON file written atomically with
// fsutil.WriteFileAtomic. It is safe for concurrent use.
type FileStore struct {
	mu   sync.Mutex
	path string
}

var _ Store = (*FileStore)(nil)

// NewFileStore returns a FileStore backed by path. It creates no directories
// or files until Save is called.
func NewFileStore(path string) (*FileStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("settings: store path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("settings: resolve store path: %w", err)
	}
	return &FileStore{path: abs}, nil
}

// Load returns the saved settings, or Defaults() when the file does not exist.
// If the file is corrupt or contains invalid configuration, Load backs it up to
// <path>.bak and returns Defaults() together with a *CorruptError wrapping
// ErrCorrupt.
func (f *FileStore) Load() (Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, err := os.Stat(f.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Defaults(), nil
		}
		return Settings{}, fmt.Errorf("settings: stat %s: %w", f.path, err)
	}

	lk, err := lockFile(f.path+".lock", false)
	if err != nil {
		return Settings{}, fmt.Errorf("settings: lock %s: %w", f.path, err)
	}
	data, readErr := os.ReadFile(f.path)
	unlockFile(lk)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return Defaults(), nil
		}
		return Settings{}, fmt.Errorf("settings: read %s: %w", f.path, readErr)
	}

	s, err := decodeSettings(f.path, data)
	if err == nil {
		return s, nil
	}
	if errors.Is(err, ErrUnsupportedSchema) {
		return Settings{}, err
	}

	// Re-check under an exclusive file lock before backing up so concurrent
	// readers/writers do not race on the corrupt file.
	lk, err = lockFile(f.path+".lock", true)
	if err != nil {
		return Defaults(), fmt.Errorf("settings: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)

	data, readErr = os.ReadFile(f.path)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return Defaults(), nil
		}
		return Settings{}, fmt.Errorf("settings: read %s: %w", f.path, readErr)
	}
	s, err = decodeSettings(f.path, data)
	if err == nil {
		return s, nil
	}
	if errors.Is(err, ErrUnsupportedSchema) {
		return Settings{}, err
	}

	backupPath, backupErr := backupCorruptFile(f.path, data)
	if backupErr != nil {
		return Defaults(), fmt.Errorf("settings: %w (backup failed: %v)", &CorruptError{
			Path:       f.path,
			BackupPath: backupPath,
			Err:        err,
		}, backupErr)
	}
	return Defaults(), &CorruptError{
		Path:       f.path,
		BackupPath: backupPath,
		Err:        err,
	}
}

// Save validates, normalizes and atomically writes s to disk.
func (f *FileStore) Save(s Settings) error {
	normalized, err := normalizeAndValidate(s)
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: marshal: %w", err)
	}
	data = append(data, '\n')

	f.mu.Lock()
	defer f.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("settings: create directory: %w", err)
	}
	lk, err := lockFile(f.path+".lock", true)
	if err != nil {
		return fmt.Errorf("settings: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)

	if err := prepareSaveLocked(f.path); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(f.path, data, 0o600); err != nil {
		return fmt.Errorf("settings: write %s: %w", f.path, err)
	}
	return nil
}

// prepareSaveLocked inspects an existing settings file under the exclusive
// lock before Save replaces it: future-schema files are rejected untouched,
// while corrupt or invalid files are backed up to <path>.bak first. If the
// backup fails, the original file is preserved and Save aborts.
func prepareSaveLocked(path string) error {
	existing, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("settings: read %s: %w", path, err)
	}
	if _, decodeErr := decodeSettings(path, existing); decodeErr != nil {
		if errors.Is(decodeErr, ErrUnsupportedSchema) {
			return decodeErr
		}
		backupPath, backupErr := backupCorruptFile(path, existing)
		if backupErr != nil {
			return fmt.Errorf("settings: %w (backup failed: %v)", &CorruptError{
				Path:       path,
				BackupPath: backupPath,
				Err:        decodeErr,
			}, backupErr)
		}
	}
	return nil
}

func decodeSettings(path string, data []byte) (Settings, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return Settings{}, err
	}
	if obj == nil {
		return Settings{}, errors.New("expected JSON object")
	}

	schema := 0
	if rawSchema, ok := obj["schema"]; ok {
		if err := json.Unmarshal(rawSchema, &schema); err != nil {
			return Settings{}, fmt.Errorf("invalid schema field: %w", err)
		}
		if schema < 0 {
			return Settings{}, fmt.Errorf("negative schema version %d", schema)
		}
	}

	if schema > SchemaVersion {
		return Settings{}, &UnsupportedSchemaError{
			Path:      path,
			Found:     schema,
			Supported: SchemaVersion,
		}
	}

	for v := schema; v < SchemaVersion; v++ {
		if err := upgradeSchema(obj, v); err != nil {
			return Settings{}, fmt.Errorf("upgrade schema %d->%d: %w", v, v+1, err)
		}
	}

	upgraded, err := json.Marshal(obj)
	if err != nil {
		return Settings{}, err
	}

	s := Defaults()
	if err := json.Unmarshal(upgraded, &s); err != nil {
		return Settings{}, err
	}

	return normalizeAndValidate(s)
}

// upgradeSchema migrates a settings JSON object from schema version from to
// from+1. Future schema versions add a case here.
func upgradeSchema(obj map[string]json.RawMessage, from int) error {
	switch from {
	case 0:
		obj["schema"] = json.RawMessage("1")
		return nil
	default:
		return fmt.Errorf("no migrator for schema version %d", from)
	}
}

func normalizeAndValidate(s Settings) (Settings, error) {
	if s.Schema == 0 {
		s.Schema = SchemaVersion
	}
	if s.Schema < 0 || s.Schema > SchemaVersion {
		return Settings{}, fmt.Errorf("settings: invalid schema version %d", s.Schema)
	}
	if s.DownloadSource == "" {
		s.DownloadSource = DefaultDownloadSource
	}
	if s.DownloadConcurrency < 0 {
		return Settings{}, fmt.Errorf("settings: downloadConcurrency must be non-negative, got %d", s.DownloadConcurrency)
	}
	if s.MaxMemoryMB < 0 {
		return Settings{}, fmt.Errorf("settings: maxMemoryMB must be non-negative, got %d", s.MaxMemoryMB)
	}
	if s.GameRoot != "" {
		if !filepath.IsAbs(s.GameRoot) {
			return Settings{}, fmt.Errorf("settings: gameRoot must be an absolute path, got %q", s.GameRoot)
		}
		s.GameRoot = filepath.Clean(s.GameRoot)
	}
	if s.Network.ProxyMode == "" {
		s.Network.ProxyMode = netx.ProxySystem
	}
	if s.Network.DialTimeout < 0 {
		return Settings{}, fmt.Errorf("settings: dialTimeout must be non-negative, got %v", s.Network.DialTimeout)
	}
	if s.Network.ResponseHeaderTimeout < 0 {
		return Settings{}, fmt.Errorf("settings: responseHeaderTimeout must be non-negative, got %v", s.Network.ResponseHeaderTimeout)
	}
	if s.Network.ProxyMode == netx.ProxyManual {
		rawURL := strings.TrimSpace(s.Network.ProxyURL)
		if rawURL == "" {
			return Settings{}, errors.New("settings: manual proxy requires a proxy URL")
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			return Settings{}, fmt.Errorf("settings: invalid proxy URL: %w", err)
		}
		if u.Host == "" {
			return Settings{}, fmt.Errorf("settings: proxy URL %q has no host", rawURL)
		}
		s.Network.ProxyURL = rawURL
	}
	if _, err := netx.NewClient(s.Network, nil); err != nil {
		return Settings{}, fmt.Errorf("settings: invalid network config: %w", err)
	}
	return s, nil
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
