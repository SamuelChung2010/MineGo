package gui

import (
	"context"

	"github.com/SamuelChung2010/MineGo/core/event"
)

// Pump moves Core's event batches onto the main thread until ctx ends or
// the subscription closes: one post per batch, so the main thread's load is
// bounded by the subscription's interval, not by how many events Core
// publishes. post is ui.Context.Post or mygo.Window.Update; both return
// without waiting, so a slow frame never blocks Core.
//
// Run Pump on its own goroutine. It closes sub when ctx ends.
func Pump(ctx context.Context, sub event.Subscription, post func(func()), apply func([]event.Event)) {
	for {
		select {
		case <-ctx.Done():
			sub.Close()
			return
		case batch, ok := <-sub.C():
			if !ok {
				return
			}
			post(func() { apply(batch) })
		}
	}
}
