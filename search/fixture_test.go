package search

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

func TestFixtureExpectations(t *testing.T) {
	dir := "../testdata/fixtures/index"
	var corpus struct {
		Lineage   string
		Revision  uint64
		Documents []struct {
			ID               uint32
			URL, Title, File string
		}
	}
	var expected struct {
		Queries []struct {
			Query, Profile string
			Results        []struct {
				URL       string
				Score     float64
				Positions []uint32
			}
		}
	}
	for name, v := range map[string]any{"corpus.json": &corpus, "expected.json": &expected} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	var docs []index.Document
	for _, d := range corpus.Documents {
		b, err := os.ReadFile(filepath.Join(dir, d.File))
		if err != nil {
			t.Fatal(err)
		}
		e, err := analysis.ExtractHTML(d.URL, b)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, index.Document{ID: d.ID, URL: d.URL, Title: d.Title, Extraction: e})
	}
	out, err := index.Build(docs, index.Options{Lineage: corpus.Lineage, Revision: corpus.Revision})
	if err != nil {
		t.Fatal(err)
	}
	f := &MapFetcher{Files: map[string][]byte{"head.json": out.Head}}
	for p, b := range out.Files {
		f.Files[p] = b
	}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range expected.Queries {
		res, err := e.Search(context.Background(), q.Query, q.Profile)
		if err != nil {
			t.Fatalf("%s: %v", q.Query, err)
		}
		if len(res) != len(q.Results) {
			t.Errorf("%s/%s: %d results, want %d: %+v", q.Query, q.Profile, len(res), len(q.Results), res)
			continue
		}
		for i, r := range res {
			resolved, err := e.ResolveReference(context.Background(), r.Reference())
			if err != nil {
				t.Fatal(err)
			}
			r.URL = resolved.URL
			w := q.Results[i]
			if r.URL != w.URL || math.Abs(r.Score-w.Score) > 1e-9 || len(r.Positions) != len(w.Positions) {
				t.Errorf("%s/%s #%d: %s %.12f %v, want %s %.12f %v", q.Query, q.Profile, i, r.URL, r.Score, r.Positions, w.URL, w.Score, w.Positions)
				continue
			}
			for j := range r.Positions {
				if r.Positions[j] != w.Positions[j] {
					t.Errorf("%s/%s #%d positions %v, want %v", q.Query, q.Profile, i, r.Positions, w.Positions)
					break
				}
			}
		}
	}
}
