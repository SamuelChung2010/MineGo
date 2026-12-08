// Package instance manages MineGo's instances: an installed version plus the
// choices made for it (isolated game directory, Java, memory, arguments).
// It also keeps the official launcher's launcher_profiles.json readable and
// valid for loader installers that need it (reuse checklist A9, C11).
//
// Owner: task "stores: settings, instances and accounts".
package instance

import (
	"context"
	"time"
)

// Instance is a launchable configuration of a version.
type Instance struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	VersionID string `json:"versionId"`
	// Isolated gives the instance its own game directory (saves, mods,
	// options) under versions/<VersionID>/, as PCL's version isolation.
	Isolated bool `json:"isolated"`
	// JavaPath overrides Java selection when set.
	JavaPath string `json:"javaPath,omitempty"`
	// MaxMemoryMB overrides the default heap size when positive.
	MaxMemoryMB int       `json:"maxMemoryMB,omitempty"`
	JVMArgs     []string  `json:"jvmArgs,omitempty"`
	LastPlayed  time.Time `json:"lastPlayed,omitzero"`
}

// Store keeps instances.
type Store interface {
	List(ctx context.Context) ([]Instance, error)
	Get(ctx context.Context, id string) (Instance, error)
	Save(ctx context.Context, in Instance) error
	Delete(ctx context.Context, id string) error
}
