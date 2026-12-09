package meta

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type codedError struct {
	code      string
	msg       string
	retryable bool
}

func (e *codedError) Error() string     { return e.msg }
func (e *codedError) ErrorCode() string { return e.code }
func (e *codedError) Retryable() bool   { return e.retryable }

// Sentinel errors returned by package meta. Use errors.Is to test for them.
// Each error carries an ErrorCode() and Retryable() method so task.Manager can
// classify failures without meta importing core/task.
var (
	// ErrVersionNotFound is returned when a version exists neither locally nor
	// in the version manifest.
	ErrVersionNotFound error = &codedError{
		code: "meta.version_not_found",
		msg:  "meta: version not found",
	}

	// ErrCircularInheritance is returned when an inheritsFrom chain forms a
	// cycle or exceeds MaxInheritanceDepth.
	ErrCircularInheritance error = &codedError{
		code: "meta.circular_inheritance",
		msg:  "meta: circular inheritance",
	}

	// ErrInvalidChecksum is returned when a downloaded metadata document does
	// not match the SHA-1 advertised by the manifest.
	ErrInvalidChecksum error = &codedError{
		code:      "meta.invalid_checksum",
		msg:       "meta: invalid checksum",
		retryable: true,
	}

	// ErrInvalidPath is returned when a version ID or relative path is empty
	// or attempts to escape its target directory.
	ErrInvalidPath error = &codedError{
		code: "meta.invalid_path",
		msg:  "meta: invalid version id or path",
	}

	// ErrInvalidMavenCoord is returned when a Maven coordinate is malformed or
	// contains unsafe path segments.
	ErrInvalidMavenCoord error = &codedError{
		code: "meta.invalid_maven_coord",
		msg:  "meta: invalid maven coordinate",
	}

	// ErrNoHTTPClient is returned when a remote request is attempted without
	// an injected *http.Client.
	ErrNoHTTPClient error = &codedError{
		code: "meta.no_http_client",
		msg:  "meta: HTTP client is required for remote requests",
	}
)

// ChecksumError is returned when a fetched version document fails SHA-1
// verification against the manifest.
type ChecksumError struct {
	VersionID string
	URL       string
	Expected  string
	Actual    string
}

func (e *ChecksumError) Error() string {
	return fmt.Sprintf("meta: checksum mismatch for %s (%s): expected %s, got %s",
		e.VersionID, e.URL, e.Expected, e.Actual)
}

func (e *ChecksumError) Unwrap() error     { return ErrInvalidChecksum }
func (e *ChecksumError) ErrorCode() string { return "meta.invalid_checksum" }
func (e *ChecksumError) Retryable() bool   { return true }

// CircularInheritanceError is returned when an inheritsFrom chain visits the
// same version more than once.
type CircularInheritanceError struct {
	Chain []string
}

func (e *CircularInheritanceError) Error() string {
	return "meta: circular inheritance: " + strings.Join(e.Chain, " -> ")
}

func (e *CircularInheritanceError) Unwrap() error     { return ErrCircularInheritance }
func (e *CircularInheritanceError) ErrorCode() string { return "meta.circular_inheritance" }
func (e *CircularInheritanceError) Retryable() bool   { return false }

// HTTPError is returned when a remote metadata endpoint answers with a
// non-200 HTTP status.
type HTTPError struct {
	URL        string
	StatusCode int
	Status     string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("meta: GET %s: %s", e.URL, e.Status)
}

func (e *HTTPError) ErrorCode() string { return "meta.http_error" }

func (e *HTTPError) Retryable() bool {
	return e.StatusCode == 408 || e.StatusCode == 429 || e.StatusCode >= 500
}

// NetworkError is returned when an HTTP transport or body read fails before
// a complete response is received.
type NetworkError struct {
	URL string
	Err error
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("meta: GET %s: %v", e.URL, e.Err)
}

func (e *NetworkError) Unwrap() error     { return e.Err }
func (e *NetworkError) ErrorCode() string { return "meta.network" }
func (e *NetworkError) Retryable() bool   { return !errors.Is(e.Err, context.Canceled) }
