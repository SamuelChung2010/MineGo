package java

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

const (
	defaultProbeTimeout = 5 * time.Second
	maxProbeOutputBytes = 64 * 1024
	probeWaitDelay      = 2 * time.Second
)

// FS abstracts the filesystem calls used by Java discovery and probing so
// Windows, macOS and Linux layouts can be unit-tested on any host.
type FS interface {
	Stat(name string) (fs.FileInfo, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	ReadFile(name string) ([]byte, error)
	EvalSymlinks(path string) (string, error)
}

type osFS struct{}

func (osFS) Stat(name string) (fs.FileInfo, error)      { return os.Stat(name) }
func (osFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(name) }
func (osFS) ReadFile(name string) ([]byte, error)       { return os.ReadFile(name) }
func (osFS) EvalSymlinks(path string) (string, error)   { return filepath.EvalSymlinks(path) }

// Prober runs a Java executable to inspect its properties and version when its
// release file is absent or incomplete.
type Prober interface {
	Probe(ctx context.Context, javaPath string, args ...string) (string, error)
}

type execProber struct{}

func (execProber) Probe(ctx context.Context, javaPath string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, javaPath, args...)
	cmd.Stdin = nil
	cmd.WaitDelay = probeWaitDelay
	configureProbeCmd(cmd)

	out := &limitedBuffer{limit: maxProbeOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out

	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return out.String(), fmt.Errorf("%w: %v", ErrProbeTimeout, err)
		}
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		return out.String(), err
	}
	return out.String(), nil
}

// limitedBuffer caps captured process output so a non-Java executable cannot
// exhaust memory. It is safe for concurrent writes from stdout and stderr.
type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// RegRoot identifies a Windows registry hive.
type RegRoot int

const (
	// RegLocalMachine is HKEY_LOCAL_MACHINE.
	RegLocalMachine RegRoot = iota
	// RegCurrentUser is HKEY_CURRENT_USER.
	RegCurrentUser
)

// RegView selects the 64-bit or 32-bit Windows registry view.
type RegView int

const (
	// RegView64 accesses the 64-bit registry view (KEY_WOW64_64KEY).
	RegView64 RegView = iota
	// RegView32 accesses the 32-bit registry view (KEY_WOW64_32KEY).
	RegView32
)

// Registry reads Windows registry subkey names and string values. On
// non-Windows hosts the default implementation returns errors.ErrUnsupported.
type Registry interface {
	Subkeys(root RegRoot, path string, view RegView) ([]string, error)
	StringValue(root RegRoot, path, name string, view RegView) (string, error)
}

// Platform-aware path helpers below operate strictly according to targetOS
// rather than runtime.GOOS, so Windows/macOS/Linux discovery logic can be
// tested on any CI host.

func pSep(targetOS platform.OS) string {
	if targetOS == platform.Windows {
		return `\`
	}
	return "/"
}

func pClean(targetOS platform.OS, p string) string {
	if p == "" {
		return ""
	}
	if targetOS == platform.Windows {
		p = strings.ReplaceAll(p, "/", `\`)
		// Preserve drive root "C:\" and UNC prefix "\\".
		unc := strings.HasPrefix(p, `\\`)
		parts := strings.Split(p, `\`)
		var out []string
		for i, seg := range parts {
			if seg == "" || seg == "." {
				continue
			}
			if seg == ".." && len(out) > 0 && out[len(out)-1] != ".." && !(len(out) == 1 && strings.HasSuffix(out[0], ":")) {
				out = out[:len(out)-1]
				continue
			}
			if i == 0 && strings.HasSuffix(seg, ":") {
				out = append(out, seg)
				continue
			}
			out = append(out, seg)
		}
		if unc {
			return `\\` + strings.Join(out, `\`)
		}
		if len(out) == 1 && strings.HasSuffix(out[0], ":") {
			return out[0] + `\`
		}
		if len(out) == 0 {
			if strings.HasPrefix(p, `\`) {
				return `\`
			}
			return "."
		}
		res := strings.Join(out, `\`)
		if strings.HasPrefix(p, `\`) && !strings.HasPrefix(res, `\`) {
			return `\` + res
		}
		return res
	}
	p = strings.ReplaceAll(p, `\`, "/")
	abs := strings.HasPrefix(p, "/")
	parts := strings.Split(p, "/")
	var out []string
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(out) > 0 && out[len(out)-1] != ".." {
				out = out[:len(out)-1]
			} else if !abs {
				out = append(out, "..")
			}
			continue
		}
		out = append(out, seg)
	}
	if abs {
		return "/" + strings.Join(out, "/")
	}
	if len(out) == 0 {
		return "."
	}
	return strings.Join(out, "/")
}

func pJoin(targetOS platform.OS, elem ...string) string {
	sep := pSep(targetOS)
	var nonEmpty []string
	for _, e := range elem {
		if e != "" {
			nonEmpty = append(nonEmpty, e)
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	return pClean(targetOS, strings.Join(nonEmpty, sep))
}

func pDir(targetOS platform.OS, p string) string {
	c := pClean(targetOS, p)
	sep := pSep(targetOS)
	idx := strings.LastIndex(c, sep)
	if idx < 0 {
		return "."
	}
	if targetOS == platform.Windows {
		if idx == 2 && len(c) >= 3 && c[1] == ':' {
			return c[:3]
		}
		if idx == 0 {
			return `\`
		}
		return c[:idx]
	}
	if idx == 0 {
		return "/"
	}
	return c[:idx]
}

func pBase(targetOS platform.OS, p string) string {
	c := pClean(targetOS, p)
	sep := pSep(targetOS)
	idx := strings.LastIndex(c, sep)
	if idx < 0 {
		return c
	}
	return c[idx+1:]
}

func pSplitList(targetOS platform.OS, list string) []string {
	if list == "" {
		return nil
	}
	sep := ":"
	if targetOS == platform.Windows {
		sep = ";"
	}
	raw := strings.Split(list, sep)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if targetOS == platform.Windows {
			item = strings.Trim(item, `"`)
		}
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func pathKey(targetOS platform.OS, p string) string {
	c := pClean(targetOS, p)
	if targetOS == platform.Windows {
		return strings.ToLower(c)
	}
	return c
}
