package content

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	mrTranslate = "/translate/modrinth"
	cfTranslate = "/translate/curseforge"
)

func TestSearchFillSummaryZHBothSourcesAndCache(t *testing.T) {
	f := searchFake(t)

	var (
		mu          sync.Mutex
		mrBodies    []mrTranslateRequest
		cfBodies    []cfTranslateRequest
		mrContentCT string
		cfContentCT string
	)
	f.handle(mrTranslate, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("modrinth translate method = %s, want POST", r.Method)
		}
		var req mrTranslateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode modrinth translate request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		mrBodies = append(mrBodies, req)
		mrContentCT = r.Header.Get("Content-Type")
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"project_id":"AANobbMI","translated":"适用于 Minecraft 的高性能渲染引擎模组","original":"A high-performance...","translated_at":"2026-12-12T00:00:00Z","unknown_extra":123},
			{"project_id":"PtjYWJkn","translated":"   ","original":"A Sodium addon...","translated_at":"2026-12-12T00:00:00Z"},
			{"project_id":"NEWMOD01","translated":"新模组的中文简介","original":"New mod"}
		]`))
	})
	f.handle(cfTranslate, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("curseforge translate method = %s, want POST", r.Method)
		}
		var req cfTranslateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode curseforge translate request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		cfBodies = append(cfBodies, req)
		cfContentCT = r.Header.Get("Content-Type")
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"modid":238222,"translated":"查看物品与合成配方","original":"View Items and Recipes","translated_at":"2026-12-12T00:00:00Z","extra":"ignored"}
		]`))
	})

	s := f.service("")
	res, err := s.Search(context.Background(), Query{Type: Mod})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Projects) != 3 {
		t.Fatalf("got %d projects, want 3", len(res.Projects))
	}

	// Verify one batch POST per source with exact IDs (CF Sodium was deduped out by merge).
	if f.count(mrTranslate) != 1 || f.count(cfTranslate) != 1 {
		t.Fatalf("translate request counts: mr=%d cf=%d, want 1 each", f.count(mrTranslate), f.count(cfTranslate))
	}
	mu.Lock()
	if mrContentCT != "application/json" || cfContentCT != "application/json" {
		t.Errorf("Content-Type: mr=%q cf=%q", mrContentCT, cfContentCT)
	}
	if len(mrBodies) != 1 || !slices.Equal(mrBodies[0].ProjectIDs, []string{"AANobbMI", "PtjYWJkn"}) {
		t.Errorf("modrinth request bodies = %+v", mrBodies)
	}
	if len(cfBodies) != 1 || !slices.Equal(cfBodies[0].ModIDs, []int64{238222}) {
		t.Errorf("curseforge request bodies = %+v", cfBodies)
	}
	mu.Unlock()

	byKey := map[string]Project{}
	for _, p := range res.Projects {
		byKey[string(p.Source)+":"+p.ID] = p
	}
	if got := byKey["modrinth:AANobbMI"].SummaryZH; got != "适用于 Minecraft 的高性能渲染引擎模组" {
		t.Errorf("Sodium SummaryZH = %q", got)
	}
	if p := byKey["modrinth:PtjYWJkn"]; p.SummaryZH != "" || p.Summary == "" {
		t.Errorf("Sodium Extra should keep original summary and empty SummaryZH: %+v", p)
	}
	if got := byKey["curseforge:238222"].SummaryZH; got != "查看物品与合成配方" {
		t.Errorf("JEI SummaryZH = %q", got)
	}

	// Second identical search hits cache for all IDs (including negative-cached PtjYWJkn): 0 new requests.
	res2, err := s.Search(context.Background(), Query{Type: Mod})
	if err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 1 || f.count(cfTranslate) != 1 {
		t.Fatalf("second search should use cache: mr=%d cf=%d", f.count(mrTranslate), f.count(cfTranslate))
	}
	for _, p := range res2.Projects {
		if p.ID == "AANobbMI" && p.SummaryZH != "适用于 Minecraft 的高性能渲染引擎模组" {
			t.Errorf("cached Sodium SummaryZH = %q", p.SummaryZH)
		}
		if p.ID == "238222" && p.SummaryZH != "查看物品与合成配方" {
			t.Errorf("cached JEI SummaryZH = %q", p.SummaryZH)
		}
		if p.ID == "PtjYWJkn" && p.SummaryZH != "" {
			t.Errorf("cached empty SummaryZH = %q", p.SummaryZH)
		}
	}

	// Partial cache hit: search returns one cached ID (AANobbMI) and one new ID (NEWMOD01).
	// Only NEWMOD01 must be requested.
	f.json(mrSearch, `{"hits":[
		{"project_id":"AANobbMI","project_type":"mod","slug":"sodium","author":"jellysquid3","title":"Sodium","description":"Original Sodium","downloads":100,"date_modified":"2026-12-08T17:00:43Z"},
		{"project_id":"NEWMOD01","project_type":"mod","slug":"new-mod","author":"dev","title":"New Mod","description":"Original New Mod","downloads":50,"date_modified":"2026-12-08T17:00:43Z"}
	],"offset":0,"limit":20,"total_hits":2}`)
	res3, err := s.Search(context.Background(), Query{Type: Mod, Source: Modrinth})
	if err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 2 {
		t.Fatalf("partial cache hit: mrTranslate count = %d, want 2", f.count(mrTranslate))
	}
	mu.Lock()
	lastMR := mrBodies[len(mrBodies)-1]
	mu.Unlock()
	if !slices.Equal(lastMR.ProjectIDs, []string{"NEWMOD01"}) {
		t.Errorf("partial cache hit requested %v, want [NEWMOD01]", lastMR.ProjectIDs)
	}
	if res3.Projects[0].SummaryZH != "适用于 Minecraft 的高性能渲染引擎模组" || res3.Projects[1].SummaryZH != "新模组的中文简介" {
		t.Errorf("partial cache hit summaries = %q, %q", res3.Projects[0].SummaryZH, res3.Projects[1].SummaryZH)
	}

	// A separate Service instance has its own cache (no package-level cache).
	s2 := f.service("")
	if _, err := s2.Search(context.Background(), Query{Type: Mod, Source: Modrinth}); err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 3 {
		t.Errorf("second Service instance did not make its own request: count = %d, want 3", f.count(mrTranslate))
	}
}

func TestSearchTranslateFailuresFallbackToOriginal(t *testing.T) {
	cases := []struct {
		name    string
		handler func(release <-chan struct{}) http.HandlerFunc
	}{
		{
			name: "http 404",
			handler: func(<-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusNotFound)
				}
			},
		},
		{
			name: "http 500",
			handler: func(<-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}
			},
		},
		{
			name: "invalid json",
			handler: func(<-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{broken`))
				}
			},
		},
		{
			name: "wrong json shape object",
			handler: func(<-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{"error":"bad format"}`))
				}
			},
		},
		{
			name: "json null",
			handler: func(<-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`null`))
				}
			},
		},
		{
			name: "timeout",
			handler: func(release <-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					select {
					case <-release:
					case <-r.Context().Done():
					}
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := searchFake(t)
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			h := tc.handler(release)
			f.handle(mrTranslate, h)
			f.handle(cfTranslate, h)

			s := f.service("")
			s.translator.timeout = 40 * time.Millisecond

			var (
				logMu sync.Mutex
				logs  []string
			)
			s.translator.logf = func(format string, args ...any) {
				logMu.Lock()
				logs = append(logs, format)
				logMu.Unlock()
			}

			start := time.Now()
			res, err := s.Search(context.Background(), Query{Type: Mod})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Search failed on translate error: %v", err)
			}
			if tc.name == "timeout" && elapsed > time.Second {
				t.Errorf("timeout took %v, expected prompt return", elapsed)
			}
			if len(res.Projects) != 3 {
				t.Fatalf("got %d projects, want 3", len(res.Projects))
			}
			for _, p := range res.Projects {
				if p.Summary == "" {
					t.Errorf("%s/%s lost original Summary", p.Source, p.ID)
				}
				if p.SummaryZH != "" {
					t.Errorf("%s/%s got unexpected SummaryZH = %q", p.Source, p.ID, p.SummaryZH)
				}
			}
			logMu.Lock()
			logCount := len(logs)
			logMu.Unlock()
			if logCount == 0 {
				t.Error("expected translation failure to be logged")
			}

			// Transient failures must not be cached: after recovery, the next Search succeeds.
			f.json(mrTranslate, `[{"project_id":"AANobbMI","translated":"钠渲染引擎"}]`)
			f.json(cfTranslate, `[{"modid":238222,"translated":"物品管理器"}]`)
			res2, err := s.Search(context.Background(), Query{Type: Mod})
			if err != nil {
				t.Fatalf("recovery Search failed: %v", err)
			}
			foundMR, foundCF := false, false
			for _, p := range res2.Projects {
				if p.Source == Modrinth && p.ID == "AANobbMI" && p.SummaryZH == "钠渲染引擎" {
					foundMR = true
				}
				if p.Source == CurseForge && p.ID == "238222" && p.SummaryZH == "物品管理器" {
					foundCF = true
				}
			}
			if !foundMR || !foundCF {
				t.Errorf("recovery after %s failed: foundMR=%v foundCF=%v", tc.name, foundMR, foundCF)
			}
		})
	}
}

func TestSearchTranslateSingleSourceAndEmpty(t *testing.T) {
	f := searchFake(t)
	f.json(mrTranslate, `[{"project_id":"AANobbMI","translated":"钠"}]`)
	f.json(cfTranslate, `[{"modid":238222,"translated":"JEI 译文"}]`)

	s := f.service("")
	if _, err := s.Search(context.Background(), Query{Type: Mod, Source: Modrinth}); err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 1 || f.count(cfTranslate) != 0 {
		t.Errorf("Modrinth-only search: mr=%d cf=%d, want 1 and 0", f.count(mrTranslate), f.count(cfTranslate))
	}

	if _, err := s.Search(context.Background(), Query{Type: Mod, Source: CurseForge}); err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 1 || f.count(cfTranslate) != 1 {
		t.Errorf("CurseForge-only search: mr=%d cf=%d, want 1 and 1", f.count(mrTranslate), f.count(cfTranslate))
	}

	// Empty search result triggers 0 translate requests.
	f.json(mrSearch, `{"hits":[],"offset":0,"limit":20,"total_hits":0}`)
	sEmpty := f.service("")
	if _, err := sEmpty.Search(context.Background(), Query{Type: Mod, Source: Modrinth}); err != nil {
		t.Fatal(err)
	}
	if f.count(mrTranslate) != 1 || f.count(cfTranslate) != 1 {
		t.Errorf("empty search triggered translate requests: mr=%d cf=%d", f.count(mrTranslate), f.count(cfTranslate))
	}
}

func TestSearchTranslateConcurrent(t *testing.T) {
	f := searchFake(t)
	f.json(mrTranslate, `[{"project_id":"AANobbMI","translated":"钠渲染优化"}]`)
	f.json(cfTranslate, `[{"modid":238222,"translated":"查看物品与配方"}]`)

	s := f.service("")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			res, err := s.Search(context.Background(), Query{Type: Mod})
			if err != nil {
				t.Errorf("concurrent Search: %v", err)
				return
			}
			for _, p := range res.Projects {
				if p.Source == Modrinth && p.ID == "AANobbMI" && p.SummaryZH != "钠渲染优化" {
					t.Errorf("concurrent Sodium SummaryZH = %q", p.SummaryZH)
				}
				if p.Source == CurseForge && p.ID == "238222" && p.SummaryZH != "查看物品与配方" {
					t.Errorf("concurrent JEI SummaryZH = %q", p.SummaryZH)
				}
			}
		})
	}
	wg.Wait()
}

func TestProjectSummaryZHJSON(t *testing.T) {
	noZH := Project{Source: Modrinth, ID: "AANobbMI", Summary: "Original"}
	raw, err := json.Marshal(noZH)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "summaryZh") {
		t.Errorf("empty SummaryZH should be omitted, got %s", raw)
	}

	withZH := Project{Source: Modrinth, ID: "AANobbMI", Summary: "Original", SummaryZH: "中文简介"}
	raw, err = json.Marshal(withZH)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"summaryZh":"中文简介"`) {
		t.Errorf("expected summaryZh in JSON, got %s", raw)
	}
	var roundTrip Project
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip.SummaryZH != "中文简介" {
		t.Errorf("round-trip SummaryZH = %q", roundTrip.SummaryZH)
	}
}

func TestTranslateDoesNotOverrideClientUserAgent(t *testing.T) {
	f := searchFake(t)
	var gotUA string
	f.handle(mrTranslate, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[]`))
	})
	s := f.service("")
	baseRT := s.modrinth.http.Transport
	s.translator.http = &http.Client{
		Transport: roundTripFuncTest(func(req *http.Request) (*http.Response, error) {
			req.Header.Set("User-Agent", "MineGo/0.1.0-test")
			if baseRT == nil {
				return http.DefaultTransport.RoundTrip(req)
			}
			return baseRT.RoundTrip(req)
		}),
	}
	if _, err := s.Search(context.Background(), Query{Type: Mod, Source: Modrinth}); err != nil {
		t.Fatal(err)
	}
	if gotUA != "MineGo/0.1.0-test" {
		t.Errorf("User-Agent = %q, want MineGo/0.1.0-test", gotUA)
	}
}

type roundTripFuncTest func(*http.Request) (*http.Response, error)

func (f roundTripFuncTest) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
