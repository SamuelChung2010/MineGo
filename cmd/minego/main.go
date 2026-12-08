// Command minego is MineGo Launcher, the desktop app.
//
// Phase 0 skeleton: it opens the main window with the GUI's navigation. Core
// is not wired in yet (task "core: facade wiring and CLI"); when it is, main
// builds Core with the system proxy from internal/mygoadapter, subscribes to
// its events and runs gui.Pump with the window's Update.
//
// Build and run with the MyGo CLI that go.mod pins:
//
//	go tool mygo dev     # development build, restarts on change
//	go tool mygo build   # packaged app in build/<os>-<arch>/
package main

import (
	"log"

	"github.com/SamuelChung2010/MineGo/internal/gui"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	m := gui.NewModel()
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "MineGo Launcher",
			Width:     960,
			Height:    600,
			MinWidth:  720,
			MinHeight: 480,
			// Opens where the user left it last time.
			StateKey: "main",
			Content:  ui.View(m.View),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
