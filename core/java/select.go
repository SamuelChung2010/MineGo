package java

import (
	"strings"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

// Select chooses the best already-available runtime for req in priority order:
//
//  1. user-specified runtime (when non-nil and non-empty),
//  2. already-installed Mojang runtime (Source == "mojang") matching Major and Arch,
//  3. discovered runtime matching Major and Arch.
//
// It returns (Runtime{}, false) when no candidate satisfies req so the caller
// can fall back to the provider chain.
func Select(req Requirement, user *Runtime, available []Runtime) (Runtime, bool) {
	if user != nil && user.Java != "" {
		chosen := *user
		if chosen.Source == "" {
			chosen.Source = "user"
		}
		return chosen, true
	}

	var bestMojang *Runtime
	var bestOther *Runtime
	for i := range available {
		rt := available[i]
		if !Matches(rt, req) {
			continue
		}
		if rt.Source == "mojang" {
			if bestMojang == nil || betterCandidate(rt, *bestMojang, req) {
				cp := rt
				bestMojang = &cp
			}
		} else {
			if bestOther == nil || betterCandidate(rt, *bestOther, req) {
				cp := rt
				bestOther = &cp
			}
		}
	}

	if bestMojang != nil {
		return *bestMojang, true
	}
	if bestOther != nil {
		return *bestOther, true
	}
	return Runtime{}, false
}

func betterCandidate(a, b Runtime, req Requirement) bool {
	// Prefer a Mojang runtime installed under the exact requested component.
	if req.Component != "" && a.Source == "mojang" && b.Source == "mojang" {
		aComp := homeHasComponent(a.Home, req.Component)
		bComp := homeHasComponent(b.Home, req.Component)
		if aComp != bComp {
			return aComp
		}
	}
	if cmp := CompareVersion(a.Version, b.Version); cmp != 0 {
		return cmp > 0
	}
	if req.Platform.OS == platform.Windows {
		aHasJavaw := a.Javaw != ""
		bHasJavaw := b.Javaw != ""
		if aHasJavaw != bHasJavaw {
			return aHasJavaw
		}
	}
	return a.Java < b.Java
}

func homeHasComponent(home, component string) bool {
	if home == "" || component == "" {
		return false
	}
	norm := strings.ReplaceAll(strings.ToLower(home), `\`, "/")
	comp := strings.ToLower(component)
	return strings.Contains("/"+norm+"/", "/"+comp+"/")
}
