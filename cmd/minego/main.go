// Command minego is MineGo Launcher, the desktop app.
//
// Task #4 wires the PCL-style MyGo native UI unconditionally to the in-memory
// Fake Core (internal/gui/fakecore) because real Core is not wired yet; task
// #11 will wire real Core by default and turn Fake Core into an opt-in switch.
//
// Build and run with the MyGo CLI that go.mod pins:
//
//	go tool mygo dev     # development build, restarts on change
//	go tool mygo build   # packaged app in build/<os>-<arch>/
package main

import (
	"context"
	"log"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/internal/gui"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	api := fakecore.New(fakecore.DemoOptions())
	defer api.Close()

	m := gui.NewModel(api)
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "MineGo Launcher",
			Width:     1040,
			Height:    680,
			MinWidth:  780,
			MinHeight: 520,
			// Opens where the user left it last time.
			StateKey: "main",
			Content:  ui.View(m.View),
		})

		ctx, cancel := context.WithCancel(context.Background())
		sub := api.Subscribe(event.SubscribeOptions{Interval: 100 * time.Millisecond})
		go gui.Pump(ctx, sub, win.Update, m.Apply)
		m.RefreshAsync(ctx, win.Update)
		win.OnClosed(func() {
			cancel()
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
