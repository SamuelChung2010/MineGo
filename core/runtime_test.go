package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func TestRuntimeRequirement(t *testing.T) {
	for _, os := range []platform.OS{platform.MacOS, platform.Windows, platform.Linux} {
		for _, arch := range []platform.Arch{platform.X86_64, platform.ARM64} {
			p := platform.Platform{OS: os, Arch: arch}
			want := p
			if os == platform.MacOS && arch == platform.ARM64 {
				want.Arch = platform.X86_64
				want.Emulated = true
			}
			for _, v := range []*meta.JavaVersion{nil, {MajorVersion: 8, Component: "jre-legacy"}} {
				got := runtimeRequirement(&meta.ClientJSON{JavaVersion: v}, p)
				if got.Platform != want || got.Major != 8 || got.Component != "jre-legacy" {
					t.Errorf("legacy on %v: %+v", p, got)
				}
			}
			got := runtimeRequirement(&meta.ClientJSON{JavaVersion: &meta.JavaVersion{MajorVersion: 21, Component: "java-runtime-delta"}}, p)
			if got.Platform != p || got.Major != 21 || got.Component != "java-runtime-delta" {
				t.Errorf("modern on %v: %+v", p, got)
			}
		}
	}
}

func TestCancelQueuedJava(t *testing.T) {
	s := newTestService(t)
	s.javaSlot <- struct{}{}
	defer func() { <-s.javaSlot }()
	rec := record(t, s)
	id := s.tasks.Start("wait for Java", func(h task.Handle) error {
		_, err := s.ensureJava(h, java.Requirement{}, "")
		return err
	})
	rec.waitFor(t, "Java stage", func(e event.Event) bool { return e.TaskID == string(id) && e.Stage == "java" })
	s.Cancel(id)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second*5)
	defer cancel()
	if err := s.tasks.Wait(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting for Java: %v", err)
	}
}

func TestRuntimeProgressAccumulates(t *testing.T) {
	s := newTestService(t)
	id := s.tasks.Start("game and Java", func(h task.Handle) error {
		h.SetTotal(2, 100)
		h.Add(2, 100)
		j := runtimeProgress{h}
		j.SetTotal(1, 50)
		j.Add(1, 50)
		return nil
	})
	if err := s.tasks.Wait(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	p := findTask(t, s, id).Progress
	if p.Items != 3 || p.ItemsTotal != 3 || p.Bytes != 150 || p.BytesTotal != 150 {
		t.Fatalf("top-level progress: %+v", p)
	}
}
