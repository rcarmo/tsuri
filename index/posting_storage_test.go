package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// postingAssemblyStorage uses the same canonical collector and row assembler as
// BuildTerms. Tree construction and envelope compression are measured separately.
func postingAssemblyStorage(ctx context.Context, docs []FieldDocument) ([]format.Term, error) {
	groups, err := collectFieldTerms(ctx, "en", docs)
	if err != nil {
		return nil, err
	}
	rows := make([]format.Term, 0, len(groups))
	for _, key := range mapKeys(groups) {
		row, objects, err := assembleTerm(ctx, "en", "body", key, groups[key])
		if err != nil {
			return nil, err
		}
		if len(objects) != 0 || row.Body.Chunked {
			return nil, fmt.Errorf("small posting fixture unexpectedly chunked")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func TestPostingAssemblyStorage(t *testing.T) {
	docs := make([]FieldDocument, 100)
	for i := range docs {
		docs[i] = FieldDocument{ID: uint32(i), Analysis: analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 100}}
		for j := 0; j < 100; j++ {
			key := fmt.Sprintf("word%d", (i+j)%200)
			docs[i].Analysis.Terms = append(docs[i].Analysis.Terms, analysis.Term{Key: key, Surface: key, Position: uint32(j), Weight: 24, Origin: "body", Kind: analysis.KindWord})
		}
	}
	before := make([]FieldDocument, len(docs))
	copy(before, docs)
	for i := range before {
		before[i].Analysis.Terms = slices.Clone(docs[i].Analysis.Terms)
	}
	var rows []format.Term
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			var err error
			rows, err = postingAssemblyStorage(context.Background(), docs)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	if len(rows) != 199 {
		t.Fatalf("A-SC029-054 keys%d;want199", len(rows))
	}
	occurrences := 0
	for _, row := range rows {
		var key int
		if _, err := fmt.Sscanf(row.Key, "word%d", &key); err != nil || key < 0 || key >= 199 {
			t.Fatalf("A-SC029-054 unexpected key%q", row.Key)
		}
		wantDF := 0
		for id := 0; id < 100; id++ {
			if pos := key - id; pos >= 0 && pos < 100 {
				wantDF++
			}
		}
		if row.DF != uint32(wantDF) || len(row.Body.Postings) != wantDF {
			t.Fatalf("A-SC029-054 DF key%s got%d/%d want%d", row.Key, row.DF, len(row.Body.Postings), wantDF)
		}
		id := uint32(0)
		for _, p := range row.Body.Postings {
			id += p.DocDelta
			pos := key - int(id)
			if id >= 100 || pos < 0 || pos >= 100 || p.WordCount != 100 || !reflect.DeepEqual(p.Surfaces, []string{row.Key}) || len(p.Runs) != 1 {
				t.Fatalf("A-SC029-054 lost posting key%s id%d: %+v", row.Key, id, p)
			}
			r := p.Runs[0]
			if r.Weight != 24 || r.Flags != format.OriginBody|format.KindWord || r.Surface != 0 || !reflect.DeepEqual(r.Positions, []uint32{uint32(pos)}) {
				t.Fatalf("A-SC029-054 changed occurrence%s/%d: %+v", row.Key, id, r)
			}
			occurrences++
		}
	}
	if occurrences != 10000 || !reflect.DeepEqual(docs, before) {
		t.Fatalf("A-SC029-054 occurrences%d or mutated input", occurrences)
	}
	t.Logf("canonical assembly %d bytes/op", measured.AllocedBytesPerOp())
	if measured.AllocedBytesPerOp() > 4<<20 {
		t.Fatalf("A-SC029-054 assembly allocated%d;want<=4MiB", measured.AllocedBytesPerOp())
	}
}

func TestPostingDistinctDocumentStorage(t *testing.T) {
	var docs []FieldDocument
	for _, id := range []uint32{9, 3, 20} {
		_, a, err := analysis.AnalyseText("heron heron heron", "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, FieldDocument{ID: id, Analysis: a})
	}
	rows, err := postingAssemblyStorage(context.Background(), docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Key != "heron" || rows[0].DF != 3 || len(rows[0].Body.Postings) != 3 || cap(rows[0].Body.Postings) != 3 {
		t.Fatalf("A-SC029-056 distinct posting capacity: %+v", rows)
	}
	id := uint32(0)
	for i, p := range rows[0].Body.Postings {
		id += p.DocDelta
		if id != []uint32{3, 9, 20}[i] || p.WordCount != 3 || !reflect.DeepEqual(p.Surfaces, []string{"heron"}) || len(p.Runs) != 1 {
			t.Fatalf("A-SC029-056 row%d %+v", i, p)
		}
		r := p.Runs[0]
		if r.Weight != 24 || r.Flags != format.OriginBody|format.KindWord || r.Surface != 0 || !reflect.DeepEqual(r.Positions, []uint32{0, 1, 1}) {
			t.Fatalf("A-SC029-056 occurrences%+v", r)
		}
	}
}
