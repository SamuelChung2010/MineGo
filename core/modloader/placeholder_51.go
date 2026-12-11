// Package modloader: TEMPORARY placeholder for task #51 so core/content
// compiles before the contract task #49 merges. It copies the type Issue #49
// specifies and is deleted when #49 is merged into this branch.
package modloader

// Kind is a mod loader. Placeholder of #49's definition.
type Kind string

// Mod loaders. Placeholder of #49's definition.
const (
	Vanilla  Kind = ""
	Fabric   Kind = "fabric"
	Quilt    Kind = "quilt"
	Forge    Kind = "forge"
	NeoForge Kind = "neoforge"
)
