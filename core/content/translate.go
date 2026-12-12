package content

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TranslateMCIMAPI is MCIM's summary translation API root.
const TranslateMCIMAPI = "https://mod.mcimirror.top/translate"

const (
	// defaultTranslateTimeout bounds each batch translation lookup so a slow
	// translation service never stalls Search.
	defaultTranslateTimeout = 3 * time.Second
	// maxCachedTranslations bounds the in-memory translation cache per Service.
	maxCachedTranslations = 2048
)

type translateKey struct {
	source Source
	id     string
}

type mrTranslateRequest struct {
	ProjectIDs []string `json:"project_ids"`
}

type mrTranslateItem struct {
	ProjectID  string `json:"project_id"`
	Translated string `json:"translated"`
}

type cfTranslateRequest struct {
	ModIDs []int64 `json:"modids"`
}

type cfTranslateItem struct {
	ModID      json.Number `json:"modid"`
	Translated string      `json:"translated"`
}

// summaryTranslator fetches and caches Chinese project summary translations
// from MCIM for one Service instance. It is safe for concurrent use.
type summaryTranslator struct {
	http    *http.Client
	base    string
	timeout time.Duration
	logf    func(format string, args ...any)

	mu    sync.Mutex
	cache map[translateKey]string
}

func newSummaryTranslator(httpClient *http.Client, base string) *summaryTranslator {
	return &summaryTranslator{
		http:    httpClient,
		base:    strings.TrimRight(base, "/"),
		timeout: defaultTranslateTimeout,
		logf:    log.Printf,
		cache:   make(map[translateKey]string),
	}
}

// deriveTranslateBase derives the MCIM translation root from the configured
// CurseForge/Modrinth MCIM roots so tests pointing at an httptest server never
// touch the public network.
func deriveTranslateBase(mrBases []string, cfBase string) string {
	cf := strings.TrimRight(cfBase, "/")
	if prefix, ok := strings.CutSuffix(cf, "/curseforge/v1"); ok && prefix != "" {
		return prefix + "/translate"
	}
	for _, b := range mrBases {
		mr := strings.TrimRight(b, "/")
		if prefix, ok := strings.CutSuffix(mr, "/modrinth/v2"); ok && prefix != "" {
			return prefix + "/translate"
		}
	}
	if u, err := url.Parse(cf); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host + "/translate"
	}
	return TranslateMCIMAPI
}

// fill populates SummaryZH on projects in place using MCIM's batch translation
// endpoints (at most one POST per source). Any error, timeout, or unexpected
// response is logged and ignored so Search still succeeds with original text.
func (t *summaryTranslator) fill(ctx context.Context, projects []Project) {
	if t == nil || len(projects) == 0 || t.base == "" || t.http == nil || ctx.Err() != nil {
		return
	}

	var mrIDs, cfIDs []string
	mrSeen := make(map[string]struct{})
	cfSeen := make(map[string]struct{})

	t.mu.Lock()
	for i := range projects {
		p := &projects[i]
		if p.ID == "" {
			continue
		}
		if zh, ok := t.cache[translateKey{source: p.Source, id: p.ID}]; ok {
			p.SummaryZH = zh
			continue
		}
		switch p.Source {
		case Modrinth:
			if _, dup := mrSeen[p.ID]; !dup {
				mrSeen[p.ID] = struct{}{}
				mrIDs = append(mrIDs, p.ID)
			}
		case CurseForge:
			if _, dup := cfSeen[p.ID]; !dup {
				cfSeen[p.ID] = struct{}{}
				cfIDs = append(cfIDs, p.ID)
			}
		}
	}
	t.mu.Unlock()

	if len(mrIDs) == 0 && len(cfIDs) == 0 {
		return
	}

	timeout := t.timeout
	if timeout <= 0 {
		timeout = defaultTranslateTimeout
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		mrGot map[string]string
		cfGot map[string]string
		wg    sync.WaitGroup
	)
	if len(mrIDs) > 0 {
		wg.Go(func() {
			got, err := t.fetchModrinth(tctx, mrIDs)
			if err != nil {
				t.logError(Modrinth, err)
				return
			}
			t.storeCache(Modrinth, mrIDs, got)
			mrGot = got
		})
	}
	if len(cfIDs) > 0 {
		wg.Go(func() {
			validIDs, modIDs := parseCurseForgeModIDs(cfIDs)
			if len(modIDs) == 0 {
				return
			}
			got, err := t.fetchCurseForge(tctx, modIDs)
			if err != nil {
				t.logError(CurseForge, err)
				return
			}
			t.storeCache(CurseForge, validIDs, got)
			cfGot = got
		})
	}
	wg.Wait()

	for i := range projects {
		p := &projects[i]
		switch p.Source {
		case Modrinth:
			if zh := mrGot[p.ID]; zh != "" {
				p.SummaryZH = zh
			}
		case CurseForge:
			if zh := cfGot[p.ID]; zh != "" {
				p.SummaryZH = zh
			}
		}
	}
}

func (t *summaryTranslator) fetchModrinth(ctx context.Context, ids []string) (map[string]string, error) {
	var items []mrTranslateItem
	if err := postJSON(ctx, t.http, t.base+"/modrinth", mrTranslateRequest{ProjectIDs: ids}, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, errors.New("content: translate modrinth: unexpected null response")
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		if it.ProjectID == "" {
			continue
		}
		if zh := strings.TrimSpace(it.Translated); zh != "" {
			out[it.ProjectID] = zh
		}
	}
	return out, nil
}

func (t *summaryTranslator) fetchCurseForge(ctx context.Context, modIDs []int64) (map[string]string, error) {
	var items []cfTranslateItem
	if err := postJSON(ctx, t.http, t.base+"/curseforge", cfTranslateRequest{ModIDs: modIDs}, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, errors.New("content: translate curseforge: unexpected null response")
	}
	out := make(map[string]string, len(items))
	for _, it := range items {
		id := strings.TrimSpace(it.ModID.String())
		if id == "" {
			continue
		}
		if zh := strings.TrimSpace(it.Translated); zh != "" {
			out[id] = zh
		}
	}
	return out, nil
}

func parseCurseForgeModIDs(ids []string) ([]string, []int64) {
	validIDs := make([]string, 0, len(ids))
	modIDs := make([]int64, 0, len(ids))
	for _, id := range ids {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			continue
		}
		validIDs = append(validIDs, id)
		modIDs = append(modIDs, n)
	}
	return validIDs, modIDs
}

func (t *summaryTranslator) storeCache(source Source, reqIDs []string, got map[string]string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.cache)+len(reqIDs) > maxCachedTranslations {
		clear(t.cache)
	}
	for _, id := range reqIDs {
		t.cache[translateKey{source: source, id: id}] = got[id]
	}
}

func (t *summaryTranslator) logError(source Source, err error) {
	if t.logf != nil {
		t.logf("content: translate %s: %v", source, err)
	}
}

// postJSON POSTs reqBody as JSON to endpoint and decodes a JSON response into
// respOut. The User-Agent is the client's own (netx.NewClient sets the one
// registered with MCIM); this package never sets another.
func postJSON(ctx context.Context, c *http.Client, endpoint string, reqBody, respOut any) error {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("content: encode %s: %w", endpoint, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("content: request %s: %w", endpoint, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("content: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &StatusError{URL: endpoint, Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes+1))
	if err != nil {
		return fmt.Errorf("content: read %s: %w", endpoint, err)
	}
	if len(body) > maxJSONBytes {
		return fmt.Errorf("content: %s: response larger than %d bytes", endpoint, maxJSONBytes)
	}
	if err := json.Unmarshal(body, respOut); err != nil {
		return fmt.Errorf("content: decode %s: %w", endpoint, err)
	}
	return nil
}
