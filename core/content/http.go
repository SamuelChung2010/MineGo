package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxJSONBytes bounds one API response body. The largest real answers
// (CurseForge's category list, a long Modrinth version list) are well under 1 MiB.
const maxJSONBytes = 16 << 20

// StatusError is an API answer with an unexpected HTTP status.
type StatusError struct {
	URL    string
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("content: %s: HTTP %d", e.URL, e.Status)
}

// ErrorCode gives a failed task its event.ErrorInfo code.
func (e *StatusError) ErrorCode() string {
	if e.Status == http.StatusNotFound {
		return "content.not-found"
	}
	return "content.http"
}

// getJSON GETs url and decodes its JSON body into v. The User-Agent is the
// client's own (netx.NewClient sets the one registered with MCIM); this
// package never sets another.
func getJSON(ctx context.Context, c *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("content: request %s: %w", url, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("content: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &StatusError{URL: url, Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes+1))
	if err != nil {
		return fmt.Errorf("content: read %s: %w", url, err)
	}
	if len(body) > maxJSONBytes {
		return fmt.Errorf("content: %s: response larger than %d bytes", url, maxJSONBytes)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("content: decode %s: %w", url, err)
	}
	return nil
}

// getFirst tries path on every base in order and returns the first good
// answer. It stops early only when ctx ends; any other failure (a network
// error, a 404 from a mirror that has not cached the item yet, a bad body)
// moves on to the next base. The returned error is the last one.
func getFirst[T any](ctx context.Context, c *http.Client, bases []string, path string) (T, error) {
	var zero T
	last := errors.New("content: no API base configured")
	for _, base := range bases {
		var v T
		err := getJSON(ctx, c, base+path, &v)
		if err == nil {
			return v, nil
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		last = err
	}
	return zero, last
}
