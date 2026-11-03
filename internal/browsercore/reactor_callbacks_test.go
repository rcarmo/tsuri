package browsercore

import (
	"encoding/json"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func TestReactorClockInterruption(t *testing.T) {
	files := reactorFixture(t)
	for _, action := range []string{"cancel", "close", "next", "supply"} {
		t.Run(action, func(t *testing.T) {
			var r *Reactor
			fired := false
			r = NewReactor(search.Options{Now: func() time.Time {
				fired = true
				switch action {
				case "cancel":
					r.Cancel(r.Handle())
				case "close":
					r.Close(r.Handle())
				case "next":
					if r.Next(r.Handle()) != Misuse {
						t.Fatal("nested next accepted")
					}
				case "supply":
					if r.Supply(r.Handle(), 0, 0, 0, 0, 0) != Misuse {
						t.Fatal("nested supply accepted")
					}
				}
				return time.Unix(1, 0)
			}})
			op, s := reactorBegin(t, r, Open, []string{})
			if s != OK {
				t.Fatal(s)
			}
			for i := 0; i < 10; i++ {
				s = r.Next(op)
				if s == Error {
					b := reactorCopyOutput(t, r)
					if !fired || r.engine != nil {
						t.Fatal("interrupted open published engine")
					}
					if r.Next(op) != Error {
						t.Fatal("lost first failure")
					}
					if string(reactorCopyOutput(t, r)) != string(b) {
						t.Fatal("failure changed")
					}
					r.Close(op)
					return
				}
				if s != Need {
					t.Fatalf("unexpected status %d", s)
				}
				var n reactorNeed
				if err := json.Unmarshal(reactorCopyOutput(t, r), &n); err != nil {
					t.Fatal(err)
				}
				b := files[n.Path]
				h := reactorInput(t, r, b)
				s = r.Supply(op, uint32(n.Kind), n.TokenLow, n.TokenHigh, h, 0)
				r.InputRelease(h)
				if s == Error {
					b := reactorCopyOutput(t, r)
					if !fired || r.engine != nil {
						t.Fatal("interrupted supply published engine")
					}
					if r.Next(op) != Error || string(reactorCopyOutput(t, r)) != string(b) {
						t.Fatal("failure changed")
					}
					r.Close(op)
					return
				}
				if s != OK {
					t.Fatal(s)
				}
			}
			t.Fatal("callback did not terminate open")
		})
	}
}

// reactorBenchRun includes JSON/input copying, stages and output ownership.
// The file map is prepared before timing; no fixture parsing occurs here.
func reactorBenchRun(b *testing.B, r *Reactor, kind uint32, args []byte, files map[string][]byte) []byte {
	h := r.InputAlloc(uint32(len(args)))
	copy(r.Input(h), args)
	if r.Begin(kind, h) != OK {
		b.Fatal("begin")
	}
	r.InputRelease(h)
	op := r.Handle()
	for {
		s := r.Next(op)
		oh := r.OutputHandle()
		out := r.Output(oh)
		if s == Result {
			reactorBenchBytes = out
			r.OutputRelease(oh)
			r.Close(op)
			return out
		}
		if s != Need {
			b.Fatalf("step %d: %s", s, out)
		}
		var n reactorNeed
		if err := json.Unmarshal(out, &n); err != nil {
			b.Fatal(err)
		}
		r.OutputRelease(oh)
		data, ok := files[n.Path]
		if !ok {
			b.Fatal(n.Path)
		}
		h = r.InputAlloc(uint32(len(data)))
		copy(r.Input(h), data)
		if s := r.Supply(op, uint32(n.Kind), n.TokenLow, n.TokenHigh, h, 0); s != OK {
			b.Fatal("supply", s)
		}
		r.InputRelease(h)
	}
}

func BenchmarkReactorColdOpen(b *testing.B) {
	files := reactorFixture(b)
	args := []byte(`[]`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewReactor(search.Options{CacheBytes: -1})
		reactorBenchRun(b, r, Open, args, files)
	}
}

func BenchmarkReactorWarmData(b *testing.B) {
	files := reactorFixture(b)
	r := reactorOpen(b, files)
	args := []byte(`["heron","{\"profile\":\"en\"}"]`)
	out := reactorBenchRun(b, r, QueryKind, args, files)
	var q QueryResponse
	if err := json.Unmarshal(out, &q); err != nil {
		b.Fatal(err)
	}
	ref, err := json.Marshal(q.Results[0].Ref)
	if err != nil {
		b.Fatal(err)
	}
	in, err := json.Marshal([]string{string(ref)})
	if err != nil {
		b.Fatal(err)
	}
	reactorBenchRun(b, r, DataKind, in, files)
	engine := r.engine
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r = NewReactor(search.Options{})
		r.engine = engine
		reactorBenchRun(b, r, DataKind, in, files)
	}
}
