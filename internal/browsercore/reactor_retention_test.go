//go:build !wasm

package browsercore

import (
	"encoding/json"
	"runtime"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func reactorRetentionIdle(tb testing.TB, r *Reactor) {
	tb.Helper()
	inputs, outputs, operations := 0, 0, 0
	if r.inputHandle != 0 || r.input != nil {
		inputs++
	}
	if r.outputHandle != 0 || r.output != nil {
		outputs++
	}
	if r.op != 0 || r.hasCursor() || r.need != nil || r.args != nil || r.terminal != nil || r.kind != 0 || r.done || r.busy {
		operations++
	}
	if inputs != 0 || outputs != 0 || operations != 0 {
		tb.Fatalf("live slots: input=%d output=%d operation=%d; want 0/0/0", inputs, outputs, operations)
	}
}

// consume borrows the result only until OutputRelease. Warm runs need no I/O.
func reactorRetentionRun(tb testing.TB, r *Reactor, kind uint32, args []byte, files map[string][]byte, consume func([]byte)) {
	h := reactorInput(tb, r, args)
	status := r.Begin(kind, h)
	r.InputRelease(h)
	op := r.Handle()
	if status != OK {
		tb.Fatalf("begin %d: status %d, output %s", kind, status, r.Output(r.OutputHandle()))
	}
	for step := 0; step < 200; step++ {
		status = r.Next(op)
		out := r.OutputHandle()
		switch status {
		case Need:
			if files == nil {
				tb.Fatalf("warm operation %d requested I/O: %s", kind, r.Output(out))
			}
			var n reactorNeed
			if err := json.Unmarshal(r.Output(out), &n); err != nil {
				tb.Fatal(err)
			}
			r.OutputRelease(out)
			data, ok := files[n.Path]
			if !ok {
				tb.Fatalf("missing fixture path %s", n.Path)
			}
			h = reactorInput(tb, r, data)
			status = r.Supply(op, uint32(n.Kind), n.TokenLow, n.TokenHigh, h, 0)
			r.InputRelease(h)
			if status != OK {
				tb.Fatalf("supply: status %d", status)
			}
		case Result:
			if out == 0 || len(r.Output(out)) == 0 {
				tb.Fatal("missing result output")
			}
			if consume != nil {
				consume(r.Output(out))
			}
			r.OutputRelease(out)
			if r.Next(op) != Done {
				tb.Fatal("completion did not reach Done")
			}
			r.Close(op)
			reactorRetentionIdle(tb, r)
			return
		default:
			tb.Fatalf("step: status %d, output %s", status, r.Output(out))
		}
	}
	tb.Fatal("operation did not finish")
}

func reactorRetentionWarm(tb testing.TB) (*Reactor, []byte, []byte) {
	tb.Helper()
	files := reactorFixture(tb)
	r := NewReactor(search.Options{})
	tb.Cleanup(func() {
		r.InputRelease(r.inputHandle)
		r.OutputRelease(r.outputHandle)
		r.Close(r.Handle())
		reactorRetentionIdle(tb, r)
		r.engine = nil
	})
	reactorRetentionRun(tb, r, Open, []byte(`[]`), files, func(out []byte) {
		if string(out) != `["en"]` {
			tb.Fatalf("open: %s", out)
		}
	})
	queryArgs := []byte(`["heron","{\"profile\":\"en\",\"facets\":true}"]`)
	var dataArgs []byte
	reactorRetentionRun(tb, r, QueryKind, queryArgs, files, func(out []byte) {
		var q QueryResponse
		if err := json.Unmarshal(out, &q); err != nil {
			tb.Fatal(err)
		}
		if q.Total != 1 || len(q.Results) != 1 || q.Results[0].DocID != 0 || q.Results[0].URL != "" {
			tb.Fatalf("query: %s", out)
		}
		ref, err := json.Marshal(q.Results[0].Ref)
		if err != nil {
			tb.Fatal(err)
		}
		dataArgs, err = json.Marshal([]string{string(ref)})
		if err != nil {
			tb.Fatal(err)
		}
	})
	reactorRetentionRun(tb, r, DataKind, dataArgs, files, func(out []byte) {
		var data ResultData
		if err := json.Unmarshal(out, &data); err != nil {
			tb.Fatal(err)
		}
		if data.URL != "/a" || data.Excerpt != "heron" {
			tb.Fatalf("data: %s", out)
		}
	})
	return r, queryArgs, dataArgs
}

func reactorRetentionCache(tb testing.TB, r *Reactor, warm search.CacheStats) {
	tb.Helper()
	stats := r.engine.CacheStats()
	if stats.LimitBytes != search.DefaultCacheBytes || stats.PendingBytes != 0 || stats.PendingObjects != 0 || stats.ResidentBytes < 0 || stats.ResidentBytes > stats.LimitBytes {
		tb.Fatalf("idle cache accounting: %+v", stats)
	}
	if stats != warm {
		tb.Fatalf("fixed warm working set changed: got %+v, want %+v", stats, warm)
	}
}

// Only scalar counters survive a sample; MemStats and outputs stay local.
func reactorRetentionSample(t *testing.T, r *Reactor, cycles int, previousTotal, previousMallocs uint64) (uint64, uint64) {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	runtime.KeepAlive(r)
	t.Logf("cycles=%d after GC: HeapAlloc=%d HeapObjects=%d; phase deltas: TotalAlloc=%d Mallocs=%d", cycles, stats.HeapAlloc, stats.HeapObjects, stats.TotalAlloc-previousTotal, stats.Mallocs-previousMallocs)
	return stats.TotalAlloc, stats.Mallocs
}

func TestReactorNativeSameInstanceRetention(t *testing.T) {
	r, queryArgs, dataArgs := reactorRetentionWarm(t)
	warm := r.engine.CacheStats()
	reactorRetentionCache(t, r, warm)
	runtime.GC()
	var total, mallocs uint64
	{
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		runtime.KeepAlive(r)
		total, mallocs = stats.TotalAlloc, stats.Mallocs
		t.Logf("warm after GC: HeapAlloc=%d HeapObjects=%d; cache=%+v", stats.HeapAlloc, stats.HeapObjects, warm)
	}
	completed := 0
	for _, target := range []int{100, 200} {
		for ; completed < target; completed++ {
			reactorRetentionRun(t, r, QueryKind, queryArgs, nil, nil)
			reactorRetentionCache(t, r, warm)
			reactorRetentionRun(t, r, DataKind, dataArgs, nil, nil)
			reactorRetentionCache(t, r, warm)
		}
		total, mallocs = reactorRetentionSample(t, r, target, total, mallocs)
		reactorRetentionIdle(t, r)
		reactorRetentionCache(t, r, warm)
	}
}

func BenchmarkReactorNativeSameInstanceWarm(b *testing.B) {
	for _, kind := range []uint32{QueryKind, DataKind} {
		name := "Query"
		if kind == DataKind {
			name = "Data"
		}
		b.Run(name, func(b *testing.B) {
			r, queryArgs, dataArgs := reactorRetentionWarm(b)
			args := queryArgs
			if kind == DataKind {
				args = dataArgs
			}
			warm := r.engine.CacheStats()
			reactorRetentionCache(b, r, warm)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				reactorRetentionRun(b, r, kind, args, nil, nil)
			}
			b.StopTimer()
			reactorRetentionIdle(b, r)
			reactorRetentionCache(b, r, warm)
		})
	}
}
