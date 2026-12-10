//go:build e2e

package main

// An e2e build (-tags e2e, with the inspector kept: go build, or
// mygo build -debug) can be driven by mygo-automation for real-machine
// checks: start it with MYGO_AUTOMATION set to the path of a socket.
// Release builds leave the plugin out.
import _ "github.com/egoist/mygo/plugins/automation"
