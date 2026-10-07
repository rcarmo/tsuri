package build

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/state"
)

// BenchmarkFieldPipelineCost separates representative indexing stages, not query budgets.
func BenchmarkFieldPipelineCost(b *testing.B) {
	changes := make([]Change, 1000)
	for i := range changes {
		var body strings.Builder
		for j := 0; j < 300; j++ {
			fmt.Fprintf(&body, "word%d ", (i*17+j)%2000)
		}
		key := fmt.Sprintf("doc%04d", i)
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+body.String()+`</body></html>`))
		if err != nil {
			b.Fatal(err)
		}
		changes[i] = Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}}
	}
	ctx := context.Background()
	sink := MemorySink{}
	prepared, err := Prepare(ctx, state.New("pipeline-cost", state.Options{}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		b.Fatal(err)
	}
	for _, stage := range []string{"prepare", "validate", "snapshot"} {
		b.Run(stage, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				switch stage {
				case "prepare":
					if _, err := Prepare(ctx, state.New("pipeline-cost", state.Options{}), changes, MemorySink{}, WithSearchableFields(nil)); err != nil {
						b.Fatal(err)
					}
				case "validate":
					if _, err := CheckWithColumns(prepared.Candidate); err != nil {
						b.Fatal(err)
					}
				case "snapshot":
					data, err := state.Marshal(prepared.Candidate)
					if err != nil {
						b.Fatal(err)
					}
					b.ReportMetric(float64(len(data)), "stored-bytes/op")
				}
			}
		})
	}
}

func BenchmarkFieldDenseTitleUpdate1k(b *testing.B) {
	var docs []Change
	for i := 0; i < 1000; i++ {
		var text strings.Builder
		for j := 0; j < 300; j++ {
			fmt.Fprintf(&text, "word%d ", (i*17+j)%2000)
		}
		key := fmt.Sprintf("doc%04d", i)
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+text.String()+`</body></html>`))
		if err != nil {
			b.Fatal(err)
		}
		docs = append(docs, Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}})
	}
	sink := MemorySink{}
	p, err := Prepare(context.Background(), state.New("dense-title", state.Options{LeafBytes: 4096, DocsPerLeaf: 256, Fanout: 16}), docs, sink, WithSearchableFields(nil))
	if err != nil {
		b.Fatal(err)
	}
	u := *docs[0].Upsert
	u.Title = "Changed title"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Prepare(context.Background(), p.Candidate, []Change{{Upsert: &u}}, sink); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFieldSnapshotStreamingCost(t *testing.T) {
	changes := make([]Change, 1000)
	for i := range changes {
		var body strings.Builder
		for j := 0; j < 300; j++ {
			fmt.Fprintf(&body, "word%d ", (i*17+j)%2000)
		}
		key := fmt.Sprintf("doc%04d", i)
		e, _ := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+body.String()+`</body></html>`))
		changes[i] = Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}}
	}
	p, err := Prepare(context.Background(), state.New("snapshot-cost", state.Options{}), changes, MemorySink{}, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := state.Marshal(p.Candidate); err != nil {
				b.Fatal(err)
			}
		}
	})
	if result.AllocedBytesPerOp() > 256<<20 {
		t.Fatalf("A-SC029-053 snapshot allocated%d;want<=256MiB", result.AllocedBytesPerOp())
	}
}
