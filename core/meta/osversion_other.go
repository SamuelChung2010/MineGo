//go:build !windows && !linux

package meta

// DetectOSVersion returns "" on macOS and other non-Windows/Linux targets:
// macOS kernel versions do not match the OS versions Mojang's rules expect.
func DetectOSVersion() string {
	return ""
}
