package core

import (
	"fmt"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Legacy LWJGL ships Intel macOS natives. Select the same target for library
// rules, Mojang's mac-os runtime manifest and command construction.
func runtimeRequirement(v *meta.ClientJSON, p platform.Platform) java.Requirement {
	var j meta.JavaVersion
	if v.JavaVersion != nil {
		j = *v.JavaVersion
	}
	req := java.RequirementFor(j.MajorVersion, j.Component, p)
	if p.OS == platform.MacOS && p.Arch == platform.ARM64 && req.Major == 8 {
		req.Platform.Arch = platform.X86_64
		req.Platform.Emulated = true
	}
	return req
}

// Java's Fetch sets its own batch total once. Keep the game's totals and
// completed counters on the same top-level task when that batch begins.
type runtimeProgress struct{ task.Handle }

func (h runtimeProgress) SetTotal(items, bytes int64) { h.AddTotal(items, bytes) }

func (s *service) ensureJava(h task.Handle, req java.Requirement, path string) (java.Runtime, error) {
	ctx := h.Context()
	h.SetStage("java")
	if req.Platform.Emulated && req.Platform.OS == platform.MacOS {
		h.Log(event.Info, "java", "旧版 Minecraft 的 macOS 原生库需要 x86_64 Java 和 Rosetta。")
	}
	if path != "" {
		rt, err := s.javas.Probe(ctx, path)
		if err != nil {
			return java.Runtime{}, fmt.Errorf("configured Java %q: %w", path, err)
		}
		rt.Source = "user"
		return rt, nil
	}
	// Ensure's internal install mutex cannot be cancelled. Admit only one
	// automatic Ensure at a time, without holding the settings or game lock.
	select {
	case s.javaSlot <- struct{}{}:
		defer func() { <-s.javaSlot }()
	case <-ctx.Done():
		return java.Runtime{}, ctx.Err()
	}
	// Component becomes a managed directory name, even for local version JSON.
	if c := req.Component; c == "." || c == ".." || strings.ContainsAny(c, "/\\:") {
		return java.Runtime{}, fmt.Errorf("invalid Java component %q", c)
	}
	rt, err := s.javas.Ensure(ctx, req, runtimeProgress{h})
	if ctx.Err() != nil {
		return java.Runtime{}, ctx.Err()
	}
	if err != nil {
		return java.Runtime{}, fmt.Errorf("prepare Java %d for %s: %w", req.Major, req.Platform, err)
	}
	return rt, nil
}
