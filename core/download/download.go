// Package download is Core's download engine: it makes files exist on disk
// with verified content, from one of several sources.
//
// Every byte Core fetches (libraries, assets, client jars, Java runtimes,
// installers, mod files) goes through an Engine, so the reliability rules
// live in one place (evaluation report §10.4; reuse checklist B3, C1):
//
//   - Same Path requested twice → downloaded once (single-flight). This
//     removes the same-file race of the evaluated library (T10).
//   - A unique temporary file per attempt; the content is verified (size and
//     every given hash) before an atomic rename into place.
//   - Resume only with a validated Content-Range (and If-Range).
//   - Stall detection: no data for StallTimeout, or speed under a floor for
//     long, aborts the attempt and moves to the next source (T14).
//   - Bounded concurrency, globally and per host; retries with backoff.
//   - Required files failing fails the call; optional files are reported.
//   - Files already present and matching are skipped; a size+mtime → hash
//     cache avoids re-hashing unchanged files on every launch (T26).
//
// Owner of the contract: shared (AGENTS.md §5). Implementation: task
// "download engine".
package download

import (
	"context"

	"github.com/SamuelChung2010/MineGo/core/task"
)

// Hash holds the expected digests of a file, lower-case hex. Empty fields
// are not checked; at least one should be set for anything executable.
type Hash struct {
	SHA1   string `json:"sha1,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	SHA512 string `json:"sha512,omitempty"`
}

// File is one file to make present.
type File struct {
	// Path is absolute and clean. Callers check it stays inside the
	// directory it belongs to (path guard) before handing it over.
	Path string `json:"path"`
	// URLs are the sources to try, in order, already routed through the
	// mirror (netx.Mirror). The official URL is normally last.
	URLs []string `json:"urls"`
	// Size is the expected size in bytes, or 0 when unknown.
	Size int64 `json:"size,omitempty"`
	Hash Hash  `json:"hash"`
	// Required files failing make Fetch fail; optional files (e.g. the
	// best-effort natives of old versions) are only reported.
	Required bool `json:"required"`
	// Executable files get the executable bit on Unix-like systems.
	Executable bool `json:"executable,omitempty"`
}

// Result is the outcome of one file.
type Result struct {
	Path string
	// Skipped is true when the file was already present and verified.
	Skipped bool
	// Source is the URL the file came from, when downloaded.
	Source string
	Err    error
}

// Report is the outcome of a Fetch, one Result per distinct Path.
type Report struct {
	Results []Result
	// Bytes is what was transferred, not counting skipped files.
	Bytes int64
}

// Engine downloads and verifies files.
type Engine interface {
	// Fetch makes every file present and verified. It reports progress to h:
	// SetTotal with every distinct file of the batch and the bytes it will
	// transfer, Add for the files already present at once, then Add as the
	// others complete. ItemsTotal−Items is thus the files still to fetch,
	// and bytes count transfers only. It returns an error wrapping every failed required file
	// (errors.Is/As work on it) and a Report in all cases.
	Fetch(ctx context.Context, files []File, h task.Handle) (Report, error)
}
