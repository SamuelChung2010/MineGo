package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

// LauncherProfilesFile is the official Minecraft launcher's profile file name.
const LauncherProfilesFile = "launcher_profiles.json"

// LauncherProfile is one entry under "profiles" in launcher_profiles.json.
// Unknown fields and key order are preserved across read/write round-trips.
type LauncherProfile struct {
	Name          string `json:"name,omitempty"`
	Type          string `json:"type,omitempty"`
	Created       string `json:"created,omitempty"`
	LastUsed      string `json:"lastUsed,omitempty"`
	LastVersionID string `json:"lastVersionId,omitempty"`
	GameDir       string `json:"gameDir,omitempty"`
	JavaDir       string `json:"javaDir,omitempty"`
	JavaArgs      string `json:"javaArgs,omitempty"`
	Icon          string `json:"icon,omitempty"`

	raw orderedObject
}

// LauncherProfiles represents a launcher_profiles.json document while
// preserving top-level key order, profile entry order, and unknown fields
// (reuse checklist A9, C11).
type LauncherProfiles struct {
	top      orderedObject
	profiles orderedObject
}

// NewLauncherProfiles returns a minimal valid launcher_profiles.json document
// acceptable to official modloader installers (Forge, NeoForge, Fabric).
func NewLauncherProfiles() *LauncherProfiles {
	return &LauncherProfiles{
		top: orderedObject{
			{key: "profiles", val: json.RawMessage("{}")},
			{key: "version", val: json.RawMessage("3")},
		},
		profiles: orderedObject{},
	}
}

// ReadLauncherProfiles reads and parses <gameRoot>/launcher_profiles.json
// while preserving entry order and unknown fields.
func ReadLauncherProfiles(gameRoot string) (*LauncherProfiles, error) {
	path, err := launcherProfilesPath(gameRoot)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("instance: read %s: %w", path, err)
	}
	lp, err := parseLauncherProfiles(data)
	if err != nil {
		return nil, fmt.Errorf("instance: parse %s: %w", path, err)
	}
	return lp, nil
}

// WriteLauncherProfiles writes lp atomically to <gameRoot>/launcher_profiles.json.
func WriteLauncherProfiles(gameRoot string, lp *LauncherProfiles) error {
	if lp == nil {
		return errors.New("instance: launcher profiles is nil")
	}
	path, err := launcherProfilesPath(gameRoot)
	if err != nil {
		return err
	}
	data, err := lp.marshalIndent()
	if err != nil {
		return fmt.Errorf("instance: marshal %s: %w", LauncherProfilesFile, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("instance: create directory for %s: %w", LauncherProfilesFile, err)
	}
	if err := fsutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("instance: write %s: %w", path, err)
	}
	return nil
}

// EnsureLauncherProfiles ensures <gameRoot>/launcher_profiles.json exists and
// is a valid JSON object containing a "profiles" object, as required by
// modloader installers.
//
// If the file is already valid, it is left untouched. If it is a valid JSON
// object missing the "profiles" key, "profiles": {} is added while preserving
// existing fields. If the file is corrupt, it is backed up to
// launcher_profiles.json.bak, replaced with a minimal valid file, and a
// *CorruptError wrapping ErrCorrupt is returned.
func EnsureLauncherProfiles(gameRoot string) error {
	path, err := launcherProfilesPath(gameRoot)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WriteLauncherProfiles(gameRoot, NewLauncherProfiles())
		}
		return fmt.Errorf("instance: read %s: %w", path, err)
	}

	var top orderedObject
	if err := json.Unmarshal(data, &top); err != nil {
		return repairCorruptLauncherProfiles(gameRoot, path, data, err)
	}

	rawProfiles, hasProfiles := top.get("profiles")
	if !hasProfiles {
		top.set("profiles", json.RawMessage("{}"))
		lp := &LauncherProfiles{top: top, profiles: orderedObject{}}
		return WriteLauncherProfiles(gameRoot, lp)
	}

	var profs orderedObject
	if err := json.Unmarshal(rawProfiles, &profs); err != nil {
		return repairCorruptLauncherProfiles(gameRoot, path, data, fmt.Errorf("invalid profiles field: %w", err))
	}
	return nil
}

func repairCorruptLauncherProfiles(gameRoot, path string, data []byte, parseErr error) error {
	backupPath, backupErr := backupCorruptFile(path, data)
	ce := &CorruptError{
		Path:       path,
		BackupPath: backupPath,
		Err:        parseErr,
	}
	if writeErr := WriteLauncherProfiles(gameRoot, NewLauncherProfiles()); writeErr != nil {
		return fmt.Errorf("instance: %w (rewrite failed: %v)", ce, writeErr)
	}
	if backupErr != nil {
		return fmt.Errorf("instance: %w (backup failed: %v)", ce, backupErr)
	}
	return ce
}

// Names returns all profile keys in their preserved order.
func (lp *LauncherProfiles) Names() []string {
	if lp == nil || len(lp.profiles) == 0 {
		return nil
	}
	names := make([]string, len(lp.profiles))
	for i, f := range lp.profiles {
		names[i] = f.key
	}
	return names
}

// Get returns the profile stored under key, if present.
func (lp *LauncherProfiles) Get(key string) (LauncherProfile, bool) {
	if lp == nil {
		return LauncherProfile{}, false
	}
	raw, ok := lp.profiles.get(key)
	if !ok {
		return LauncherProfile{}, false
	}
	p, err := decodeProfile(raw)
	if err != nil {
		return LauncherProfile{}, false
	}
	return p, true
}

// Set creates or updates the profile stored under key, preserving any unknown
// fields from the existing entry or from p.
func (lp *LauncherProfiles) Set(key string, p LauncherProfile) {
	if lp == nil {
		return
	}
	var base orderedObject
	if len(p.raw) > 0 {
		base = p.raw.clone()
	} else if existing, ok := lp.profiles.get(key); ok {
		var obj orderedObject
		if json.Unmarshal(existing, &obj) == nil {
			base = obj
		}
	}

	setOrDeleteString := func(field, val string) {
		if val == "" {
			base.delete(field)
			return
		}
		b, _ := json.Marshal(val)
		base.set(field, b)
	}
	setOrDeleteString("name", p.Name)
	setOrDeleteString("type", p.Type)
	setOrDeleteString("created", p.Created)
	setOrDeleteString("lastUsed", p.LastUsed)
	setOrDeleteString("lastVersionId", p.LastVersionID)
	setOrDeleteString("gameDir", p.GameDir)
	setOrDeleteString("javaDir", p.JavaDir)
	setOrDeleteString("javaArgs", p.JavaArgs)
	setOrDeleteString("icon", p.Icon)

	encoded, _ := json.Marshal(&base)
	lp.profiles.set(key, encoded)
}

// Delete removes the profile stored under key and reports whether it existed.
func (lp *LauncherProfiles) Delete(key string) bool {
	if lp == nil {
		return false
	}
	return lp.profiles.delete(key)
}

func (lp *LauncherProfiles) marshalIndent() ([]byte, error) {
	profsRaw, err := json.Marshal(&lp.profiles)
	if err != nil {
		return nil, err
	}
	top := lp.top.clone()
	top.set("profiles", profsRaw)
	compact, err := json.Marshal(&top)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func parseLauncherProfiles(data []byte) (*LauncherProfiles, error) {
	var top orderedObject
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	var profs orderedObject
	if rawProfiles, ok := top.get("profiles"); ok {
		if err := json.Unmarshal(rawProfiles, &profs); err != nil {
			return nil, fmt.Errorf("profiles must be a JSON object: %w", err)
		}
	}
	return &LauncherProfiles{
		top:      top,
		profiles: profs,
	}, nil
}

func decodeProfile(raw json.RawMessage) (LauncherProfile, error) {
	var obj orderedObject
	if err := json.Unmarshal(raw, &obj); err != nil {
		return LauncherProfile{}, err
	}
	var p LauncherProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return LauncherProfile{}, err
	}
	p.raw = obj
	return p, nil
}

func launcherProfilesPath(gameRoot string) (string, error) {
	if gameRoot == "" || !filepath.IsAbs(gameRoot) {
		return "", fmt.Errorf("instance: gameRoot must be an absolute path, got %q", gameRoot)
	}
	return fsutil.Within(filepath.Clean(gameRoot), LauncherProfilesFile)
}

type orderedField struct {
	key string
	val json.RawMessage
}

// orderedObject preserves JSON object key order and raw values across
// unmarshal/marshal round-trips.
type orderedObject []orderedField

func (o *orderedObject) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("expected JSON object")
	}

	var fields orderedObject
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := keyTok.(string)
		if !ok {
			return errors.New("expected string object key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return err
		}
		fields.set(key, val)
	}

	endTok, err := dec.Token()
	if err != nil {
		return err
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return errors.New("expected closing brace")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected trailing data")
	}

	*o = fields
	return nil
}

func (o *orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range *o {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(f.key)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		if len(f.val) == 0 {
			buf.WriteString("null")
		} else {
			buf.Write(f.val)
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func (o orderedObject) get(key string) (json.RawMessage, bool) {
	for _, f := range o {
		if f.key == key {
			return f.val, true
		}
	}
	return nil, false
}

func (o *orderedObject) set(key string, val json.RawMessage) {
	cp := append(json.RawMessage(nil), val...)
	for i := range *o {
		if (*o)[i].key == key {
			(*o)[i].val = cp
			return
		}
	}
	*o = append(*o, orderedField{key: key, val: cp})
}

func (o *orderedObject) delete(key string) bool {
	for i := range *o {
		if (*o)[i].key == key {
			*o = append((*o)[:i], (*o)[i+1:]...)
			return true
		}
	}
	return false
}

func (o orderedObject) clone() orderedObject {
	if len(o) == 0 {
		return nil
	}
	out := make(orderedObject, len(o))
	for i, f := range o {
		out[i] = orderedField{
			key: f.key,
			val: append(json.RawMessage(nil), f.val...),
		}
	}
	return out
}
