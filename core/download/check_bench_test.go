package download

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// BenchmarkCheck times a whole Fetch. The disk case starts each iteration
// with a freshly loaded snapshot (no file identities yet). Neither snapshot
// loading nor populating the cache is part of the check.
func BenchmarkCheck(b *testing.B) {
	dir := b.TempDir()
	files := make([]File, 4098)
	for i := range files {
		body := fmt.Sprintf("asset-%d", i)
		files[i] = fileAt(filepath.Join(dir, body), body)
		if err := os.WriteFile(files[i].Path, []byte(body), 0600); err != nil {
			b.Fatal(err)
		}
	}
	opts := Options{HashCachePath: filepath.Join(dir, "hashes.json")}
	ctx := b.Context()
	h := task.Nop(ctx)
	warm := New(&http.Client{}, opts).(*engine)
	if _, err := warm.Fetch(ctx, files, h); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"memory", "disk"} {
		for workers := 1; workers <= 4; workers++ {
			b.Run(fmt.Sprintf("%s/workers=%d", mode, workers), func(b *testing.B) {
				e := warm
				var samples []time.Duration
				for b.Loop() {
					b.StopTimer()
					if mode == "disk" {
						e = New(&http.Client{}, opts).(*engine)
					}
					e.cache.hashFile = func(context.Context, string, []byte) (fsutil.Digests, error) {
						return fsutil.Digests{}, errors.New("unexpected cache miss")
					}
					b.StartTimer()
					start := time.Now()
					_, err := e.fetch(ctx, files, h, workers)
					elapsed := time.Since(start)
					b.StopTimer()
					if err != nil {
						b.Fatal(err)
					}
					samples = append(samples, elapsed)
					b.StartTimer()
				}
				// A per-batch spike can disappear in ns/op averages.
				slices.Sort(samples)
				n := len(samples)
				median := (samples[(n-1)/2] + samples[n/2]) / 2
				b.ReportMetric(float64(median.Microseconds()), "p50-us")
				b.ReportMetric(float64(samples[(95*n-1)/100].Microseconds()), "p95-us")
				b.ReportMetric(float64(samples[n-1].Microseconds()), "max-us")
				if testing.Verbose() {
					b.Logf("batches: %v", samples)
				}
			})
		}
	}
}
