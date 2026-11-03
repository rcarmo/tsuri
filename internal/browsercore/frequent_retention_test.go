//go:build !wasm

package browsercore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

// BenchmarkFrequentRetention is an opt-in standard-Go retained-heap diagnostic.
// Each phase returns before collection; only the warmed fixture survives.
func BenchmarkFrequentRetention(b *testing.B) {
	dir := os.Getenv("TSURI_RETENTION_DIR")
	root := os.Getenv("TSURI_TMP_ROOT")
	rel, err := filepath.Rel(root, dir)
	if root == "" || dir == "" || err != nil || rel == ".." || !filepath.IsLocal(rel) {
		b.Fatal("TSURI_RETENTION_DIR must be inside TSURI_TMP_ROOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		b.Fatal(err)
	}
	f := frequentWarm(b, 10000)
	frequentSearchSink, frequentWireSink, frequentJSONSink = search.Response{}, QueryResponse{}, nil
	oldRate := runtime.MemProfileRate
	runtime.MemProfileRate = 1
	defer func() { runtime.MemProfileRate = oldRate }()
	for _, mode := range []string{"Search", "Conversion", "JSON", "Reactor"} {
		// Exercise each path before its baseline so bounded pools are warm.
		retentionOperation(b, f, mode)
		retentionSnapshot(b, f, dir, mode, 0)
		for n := 1; n <= 20; n++ {
			retentionOperation(b, f, mode)
			if n == 1 || n == 5 || n == 20 {
				retentionSnapshot(b, f, dir, mode, n)
			}
		}
	}
}

func retentionOperation(b *testing.B, f *frequentFixture, mode string) {
	b.Helper()
	switch mode {
	case "Search":
		resp, err := f.query()
		if err != nil || len(resp.Results) != 10000 {
			b.Fatalf("search: %d results, %v", len(resp.Results), err)
		}
	case "Conversion":
		q := Query(f.response)
		if q.Total != 10000 {
			b.Fatal("conversion count")
		}
	case "JSON":
		out, err := json.Marshal(f.wire)
		if err != nil || len(out) == 0 {
			b.Fatal("JSON output", err)
		}
	case "Reactor":
		if err := frequentReactor(f.reactor, f.args, func(out []byte) {
			if len(out) == 0 {
				b.Fatal("empty reactor output")
			}
		}); err != nil {
			b.Fatal(err)
		}
		reactorRetentionIdle(b, f.reactor)
	}
}

func retentionSnapshot(b *testing.B, f *frequentFixture, dir, mode string, n int) {
	b.Helper()
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	b.Logf("%s cycles=%d HeapAlloc=%d HeapObjects=%d TotalAlloc=%d NumGC=%d cache=%+v", mode, n, m.HeapAlloc, m.HeapObjects, m.TotalAlloc, m.NumGC, f.engine.CacheStats())
	name := filepath.Join(dir, mode+"-"+strconv.Itoa(n)+".pprof")
	file, err := os.Create(name)
	if err != nil {
		b.Fatal(err)
	}
	err = pprof.WriteHeapProfile(file)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		b.Fatal(err, closeErr)
	}
	runtime.KeepAlive(f)
}
