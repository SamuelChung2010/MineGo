// Package settings holds MineGo's global settings and stores them as one
// JSON file in the user's config directory, written atomically.
//
// Owner: shared type (fields are added by the tasks that need them, with
// the coordinator's agreement). Store: task "stores: settings, instances and
// accounts".
package settings

import "github.com/SamuelChung2010/MineGo/core/netx"

// SchemaVersion is the version of the settings file format.
const SchemaVersion = 1

// Settings are the user's global choices.
type Settings struct {
	Schema int `json:"schema"`
	// GameRoot is the absolute ".minecraft" directory MineGo manages.
	GameRoot string `json:"gameRoot"`
	// DownloadSource selects the mirror: "official" (default) or
	// "bmclapi" (pending its terms review, docs/ROADMAP.md).
	DownloadSource string `json:"downloadSource,omitempty"`
	// DownloadConcurrency bounds parallel downloads; zero means automatic.
	DownloadConcurrency int         `json:"downloadConcurrency,omitempty"`
	Network             netx.Config `json:"network"`
	// JavaPath, when set, is used for every version (user's choice wins).
	JavaPath string `json:"javaPath,omitempty"`
	// MaxMemoryMB is the default heap size; zero means automatic.
	MaxMemoryMB int `json:"maxMemoryMB,omitempty"`
	// Language is a BCP 47 tag ("zh-CN", "en"); empty follows the system.
	Language string `json:"language,omitempty"`
	// Theme is the interface's appearance: "light", "dark", or empty to
	// follow the system.
	Theme string `json:"theme,omitempty"`
	// SelectedInstance is the instance the launch button starts.
	SelectedInstance string `json:"selectedInstance,omitempty"`
	// MicrosoftID selects a saved Microsoft profile. Empty selects offline.
	MicrosoftID string `json:"microsoftId,omitempty"`
	// OfflineName selects a name. Only the account manager can bind it to an owner.
	OfflineName string `json:"offlineName,omitempty"`
}

// Store loads and saves settings.
type Store interface {
	// Load returns the saved settings, or defaults when none are saved.
	Load() (Settings, error)
	Save(Settings) error
}
