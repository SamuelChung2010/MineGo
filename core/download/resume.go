package download

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

// A checkpoint belongs to exactly one source and final redirect URL. Never
// persist signed URLs. Metadata is published last, so an interrupted save
// cannot associate new bytes with an old validator.
type checkpoint struct {
	Source, Final [32]byte
	Validator     string
	PrefixSHA256  string
	Offset, Total int64
}

func partialPath(path string) string {
	return filepath.Join(filepath.Dir(path), fmt.Sprintf(".minego-%x.part", sha256.Sum256([]byte(path))))
}

func discard(path string) {
	part := partialPath(path)
	os.Remove(part + ".json")
	os.Remove(part)
}

func loadPartial(f File, source string) checkpoint {
	part := partialPath(f.Path)
	var c checkpoint
	b, err := os.ReadFile(part + ".json")
	if err != nil || json.Unmarshal(b, &c) != nil || c.Source != sha256.Sum256([]byte(source)) {
		return checkpoint{}
	}
	if c.Validator == "" || c.PrefixSHA256 == "" || c.Offset <= 0 || c.Total < 0 || (c.Total > 0 && c.Offset >= c.Total) {
		return checkpoint{}
	}
	if f.Size > 0 && (c.Offset >= f.Size || c.Total > 0 && c.Total != f.Size) {
		return checkpoint{}
	}
	info, err := os.Lstat(part)
	if err != nil || !info.Mode().IsRegular() || info.Size() != c.Offset {
		return checkpoint{}
	}
	return c
}

func plannedBytes(f File) int64 {
	if len(f.URLs) == 0 {
		return f.Size
	}
	c := loadPartial(f, f.URLs[0])
	total := f.Size
	if total == 0 {
		total = c.Total
	}
	return max(0, total-c.Offset)
}

func (c checkpoint) save(path, tmp string) {
	if c.Validator == "" || c.Offset <= 0 || c.Total > 0 && c.Offset >= c.Total {
		return
	}
	part := partialPath(path)
	if err := os.Remove(part + ".json"); err != nil && !os.IsNotExist(err) {
		return
	}
	if os.Rename(tmp, part) != nil {
		return
	}
	b, err := json.Marshal(c)
	if err != nil || fsutil.WriteFileAtomic(part+".json", b, 0600) != nil {
		os.Remove(part)
	}
}

// If-Range requires a strong entity tag. A date is usable only without
// an ETag and with a sufficiently earlier Last-Modified (HTTP strong date).
func validator(h http.Header) string {
	if len(h.Values("ETag")) > 1 || len(h.Values("Last-Modified")) > 1 {
		return ""
	}
	if tag := h.Get("ETag"); tag != "" {
		if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
			return ""
		}
		for _, b := range []byte(tag[1 : len(tag)-1]) {
			if b < 0x21 || b == '"' || b == 0x7f {
				return ""
			}
		}
		return tag
	}
	modified, err := http.ParseTime(h.Get("Last-Modified"))
	date, dateErr := http.ParseTime(h.Get("Date"))
	if err == nil && dateErr == nil && date.Sub(modified).Seconds() >= 60 {
		return h.Get("Last-Modified")
	}
	return ""
}

func decimal(s string) (int64, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// We request the entire suffix. Require a single, exact interval, including
// the complete length even for chunked responses with no Content-Length.
func (c checkpoint) validate(resp *http.Response, size int64) (int64, error) {
	h := resp.Header
	if c.Offset == 0 || c.Final != sha256.Sum256([]byte(resp.Request.URL.String())) || validator(h) != c.Validator {
		return 0, errors.New("missing or changed If-Range validator or resource")
	}
	unit, span, _ := strings.Cut(h.Get("Content-Range"), " ")
	bounds, length, _ := strings.Cut(span, "/")
	first, last, _ := strings.Cut(bounds, "-")
	start, a := decimal(first)
	end, b := decimal(last)
	total, d := decimal(length)
	validSpan := a && b && d && start == c.Offset && end >= start && end == total-1
	validTotal := (c.Total == 0 || total == c.Total) && (size == 0 || total == size)
	validBody := resp.ContentLength < 0 || resp.ContentLength == total-start
	if len(h.Values("Content-Range")) != 1 || !strings.EqualFold(unit, "bytes") || !validSpan || !validTotal || !validBody {
		return 0, errors.New("invalid Content-Range or length")
	}
	return total, nil
}
