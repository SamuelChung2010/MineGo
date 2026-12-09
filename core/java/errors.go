package java

import (
	"errors"
	"fmt"
	"net/http"
)

var (
	// ErrUnsupportedRuntime is returned when a provider cannot supply a
	// runtime for the requested platform or component.
	ErrUnsupportedRuntime = errors.New("java: unsupported runtime")
	// ErrNoRuntimeFound is returned when Ensure cannot find or install any
	// Java runtime satisfying the requirement.
	ErrNoRuntimeFound = errors.New("java: no suitable runtime found")
	// ErrNotJava is returned when a probed executable is not a working Java
	// runtime.
	ErrNotJava = errors.New("java: executable is not a Java runtime")
	// ErrInvalidPath is returned when a manifest or runtime path escapes its
	// target directory or is malformed.
	ErrInvalidPath = errors.New("java: invalid path")
	// ErrNoHTTPClient is returned when MojangProvider needs to fetch metadata
	// without an injected HTTP client.
	ErrNoHTTPClient = errors.New("java: HTTP client is required")
	// ErrNoDownloadEngine is returned when MojangProvider.Install is called
	// without an injected download.Engine.
	ErrNoDownloadEngine = errors.New("java: download engine is required")
	// ErrProbeTimeout is returned when probing a Java executable exceeds the
	// configured timeout.
	ErrProbeTimeout = errors.New("java: probe timed out")
)

// HTTPError reports a non-200 HTTP response while fetching runtime metadata.
type HTTPError struct {
	URL        string
	StatusCode int
	Status     string
}

func (e *HTTPError) Error() string {
	if e.Status != "" {
		return fmt.Sprintf("java: GET %s: HTTP %s", e.URL, e.Status)
	}
	return fmt.Sprintf("java: GET %s: HTTP %d", e.URL, e.StatusCode)
}

// ErrorCode returns a stable machine-readable code for task events.
func (e *HTTPError) ErrorCode() string { return "java.http" }

// Retryable reports whether the HTTP status is typically transient.
func (e *HTTPError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}

// ChecksumError reports a SHA-1 mismatch on a downloaded runtime manifest.
type ChecksumError struct {
	URL      string
	Expected string
	Actual   string
}

func (e *ChecksumError) Error() string {
	return fmt.Sprintf("java: checksum mismatch for %s: got %s, want %s", e.URL, e.Actual, e.Expected)
}

// ErrorCode returns a stable machine-readable code for task events.
func (e *ChecksumError) ErrorCode() string { return "java.checksum" }
