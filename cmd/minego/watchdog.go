//go:build !e2e

package main

import "context"

// watchMainThread is a no-op outside e2e builds (see watchdog_e2e.go).
func watchMainThread(context.Context) {}
