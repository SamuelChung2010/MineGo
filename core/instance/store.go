package instance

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

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

// SchemaVersion is the version of the instances file format.
const SchemaVersion = 1

// ErrNotFound is returned when an instance ID does not exist in the store.
var ErrNotFound = errors.New("instance: not found")

// ErrCorrupt is wrapped by errors returned when an instance or launcher
// profiles file is corrupt and had to be backed up.
var ErrCorrupt = errors.New("instance: corrupt file")

// ErrUnsupportedSchema is wrapped by errors returned when an instances file
// has a schema version newer than SchemaVersion.
var ErrUnsupportedSchema = errors.New("instance: unsupported schema version")

// CorruptError reports that a file could not be parsed, was backed up to
// BackupPath, and defaults were used so the caller can continue and inform the
// user.
type CorruptError struct {
	Path       string
	BackupPath string
	Err        error
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("instance file %s was corrupt (%v); backed up to %s and reset to defaults", e.Path, e.Err, e.BackupPath)
}

// Unwrap returns ErrCorrupt and the underlying parse error.
func (e *CorruptError) Unwrap() []error {
	return []error{ErrCorrupt, e.Err}
}

// UnsupportedSchemaError reports that an instances file uses a schema version
// newer than SchemaVersion. The file is left untouched on disk.
type UnsupportedSchemaError struct {
	Path      string
	Found     int
	Supported int
}

func (e *UnsupportedSchemaError) Error() string {
	return fmt.Sprintf("instance file %s has schema version %d, newer than supported version %d", e.Path, e.Found, e.Supported)
}

// Unwrap returns ErrUnsupportedSchema.
func (e *UnsupportedSchemaError) Unwrap() error {
	return ErrUnsupportedSchema
}

type storeFile struct {
	Schema    int        `json:"schema"`
	Instances []Instance `json:"instances"`
}

// FileStore keeps all instances in a single JSON file written atomically via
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
		return nil, errors.New("instance: store path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("instance: resolve store path: %w", err)
	}
	return &FileStore{path: abs}, nil
}

// List returns all saved instances in storage order, or an empty slice when
// the file does not exist.
func (f *FileStore) List(ctx context.Context) ([]Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	list, err := f.loadWithLock(ctx)
	if err != nil {
		return nil, err
	}
	return cloneInstances(list), nil
}

// Get returns the instance with the given id, or ErrNotFound if absent.
func (f *FileStore) Get(ctx context.Context, id string) (Instance, error) {
	if err := ctx.Err(); err != nil {
		return Instance{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Instance{}, err
	}

	list, err := f.loadWithLock(ctx)
	if err != nil {
		return Instance{}, err
	}
	for _, in := range list {
		if in.ID == id {
			return cloneInstance(in), nil
		}
	}
	return Instance{}, fmt.Errorf("instance: %q: %w", id, ErrNotFound)
}

// Save creates or updates an instance by ID and writes the store atomically.
func (f *FileStore) Save(ctx context.Context, in Instance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateInstance(in); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("instance: create directory: %w", err)
	}
	lk, err := lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return fmt.Errorf("instance: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)
	if err := ctx.Err(); err != nil {
		return err
	}

	list, err := f.loadLocked()
	if err != nil {
		return err
	}

	cp := cloneInstance(in)
	updated := false
	for i := range list {
		if list[i].ID == cp.ID {
			list[i] = cp
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, cp)
	}
	return f.writeLocked(list)
}

// Delete removes the instance with the given id, or returns ErrNotFound.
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
			return fmt.Errorf("instance: %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("instance: stat %s: %w", f.path, err)
	}
	lk, err := lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return fmt.Errorf("instance: lock %s: %w", f.path, err)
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
		return fmt.Errorf("instance: %q: %w", id, ErrNotFound)
	}
	list = slices.Delete(list, idx, idx+1)
	return f.writeLocked(list)
}

// loadWithLock reads the store under a shared file lock when the file exists,
// upgrading to an exclusive lock before backing up a corrupt file.
func (f *FileStore) loadWithLock(ctx context.Context) ([]Instance, error) {
	if _, err := os.Stat(f.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("instance: stat %s: %w", f.path, err)
	}

	lk, err := lockFile(ctx, f.path+".lock", false)
	if err != nil {
		return nil, fmt.Errorf("instance: lock %s: %w", f.path, err)
	}
	data, readErr := os.ReadFile(f.path)
	unlockFile(lk)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("instance: read %s: %w", f.path, readErr)
	}

	list, err := decodeInstances(f.path, data)
	if err == nil {
		return list, nil
	}
	if errors.Is(err, ErrUnsupportedSchema) {
		return nil, err
	}

	lk, err = lockFile(ctx, f.path+".lock", true)
	if err != nil {
		return nil, fmt.Errorf("instance: lock %s: %w", f.path, err)
	}
	defer unlockFile(lk)
	return f.loadLocked()
}

func (f *FileStore) loadLocked() ([]Instance, error) {
	data, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("instance: read %s: %w", f.path, err)
	}

	list, err := decodeInstances(f.path, data)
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
			return nil, fmt.Errorf("instance: %w (backup failed: %v)", ce, backupErr)
		}
		return nil, ce
	}
	return list, nil
}

func (f *FileStore) writeLocked(list []Instance) error {
	if list == nil {
		list = []Instance{}
	}
	doc := storeFile{
		Schema:    SchemaVersion,
		Instances: list,
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("instance: marshal: %w", err)
	}
	data = append(data, '\n')

	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("instance: create directory: %w", err)
	}
	if err := fsutil.WriteFileAtomic(f.path, data, 0o600); err != nil {
		return fmt.Errorf("instance: write %s: %w", f.path, err)
	}
	return nil
}

func decodeInstances(path string, data []byte) ([]Instance, error) {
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
	return doc.Instances, nil
}

func upgradeSchema(obj map[string]json.RawMessage, from int) error {
	switch from {
	case 0:
		obj["schema"] = json.RawMessage("1")
		if _, ok := obj["instances"]; !ok {
			obj["instances"] = json.RawMessage("[]")
		}
		return nil
	default:
		return fmt.Errorf("no migrator for schema version %d", from)
	}
}

func validateInstance(in Instance) error {
	if strings.TrimSpace(in.ID) == "" {
		return errors.New("instance: id must not be empty")
	}
	if in.MaxMemoryMB < 0 {
		return fmt.Errorf("instance: maxMemoryMB must be non-negative, got %d", in.MaxMemoryMB)
	}
	if in.VersionID != "" {
		if err := validateVersionSegment(in.VersionID); err != nil {
			return err
		}
	}
	return nil
}

func validateVersionSegment(versionID string) error {
	if versionID == "" || versionID == "." || versionID == ".." || strings.ContainsAny(versionID, "/\\\x00") {
		return fmt.Errorf("instance: invalid versionId %q", versionID)
	}
	return nil
}

func cloneInstance(in Instance) Instance {
	cp := in
	cp.JVMArgs = slices.Clone(in.JVMArgs)
	return cp
}

func cloneInstances(list []Instance) []Instance {
	if len(list) == 0 {
		return nil
	}
	out := make([]Instance, len(list))
	for i, in := range list {
		out[i] = cloneInstance(in)
	}
	return out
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
