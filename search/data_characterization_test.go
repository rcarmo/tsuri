package search

import (
	"context"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// Characterise the existing ResolveReference -> Fragment composition.
func dataBaseline(t *testing.T, columns bool) (*Engine, *MapFetcher, ResultReference, format.Descriptor) {
	t.Helper()
	ctx := context.Background()
	html := `<html lang="en"><body><p>Salmon swim upstream</p></body></html>`
	files := map[string][]byte{}
	id := uint32(1)
	if columns {
		id = 0
		ext, err := analysis.ExtractHTML("/a", []byte(html))
		if err != nil {
			t.Fatal(err)
		}
		sink := build.MemorySink{}
		p, err := build.Prepare(ctx, state.New("data-baseline", state.Options{}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ext}}}, sink)
		if err != nil {
			t.Fatal(err)
		}
		files = sink
		files["head.json"] = p.Head
	} else {
		out, err := index.Build([]index.Document{doc(t, id, "/a", html)}, index.Options{Lineage: "data-baseline", Revision: 1})
		if err != nil {
			t.Fatal(err)
		}
		files = out.Files
		files["head.json"] = out.Head
	}
	fetch := &MapFetcher{Files: files}
	e, err := Open(ctx, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if e.manifest.Schema != format.ColumnManifestSchema {
		t.Fatal("fixture builder no longer emits v2 columns")
	}
	ref := ResultReference{DocID: id, URL: "/a", Profile: "en", WordCount: 3,
		Generation: e.head.Manifest.Digest, Positions: []uint32{0, 2}, Weights: []float64{0, 7}}
	// Obtain only the descriptor from a valid preflight, then make the test cold.
	r, err := e.ResolveReference(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Fragment(ctx, r); err != nil {
		t.Fatal(err)
	}
	var fragment format.Descriptor
	for _, c := range e.cache {
		if c.desc.Kind == format.KindFragment {
			fragment = c.desc
		}
	}
	if fragment.Digest == "" {
		t.Fatal("fixture has no retained fragment")
	}
	e.resetCache()
	fetch.Requests = nil
	return e, fetch, ref, fragment
}

func dataWantResult(t *testing.T, r Result, id uint32, generation string) {
	t.Helper()
	if r.DocID != id || r.URL != "/a" || r.Score != 0 || r.profile != "en" || r.wordCount != 3 || r.generation != generation ||
		!reflect.DeepEqual(r.Positions, []uint32{0, 2}) || !reflect.DeepEqual(r.Weights, []float64{0, 7}) {
		t.Fatalf("resolved document: %+v", r)
	}
}

func dataWantFragment(t *testing.T, f *format.Fragment, id uint32) {
	t.Helper()
	if f == nil || f.DocID != id || f.URL != "/a" || f.Title != "" || f.Text != "Salmon swim upstream" ||
		!reflect.DeepEqual(f.Spans, []format.Span{{Start: 0, End: 6}, {Start: 7, End: 11}, {Start: 12, End: 20}}) {
		t.Fatalf("fragment document: %+v", f)
	}
}

func TestDataCharacterizationValidation(t *testing.T) {
	for _, columns := range []bool{false, true} {
		t.Run(map[bool]string{false: "index-v2", true: "prepare-v2"}[columns], func(t *testing.T) {
			for _, name := range []string{"generation", "profile", "alignment", "position", "weight", "id", "url", "word-count"} {
				t.Run(name, func(t *testing.T) {
					e, fetch, ref, fragment := dataBaseline(t, columns)
					want := format.CodeInvalid
					switch name {
					case "generation":
						ref.Generation = "old"
						want = CodeStaleResult
					case "profile":
						ref.Profile = "pt"
					case "alignment":
						ref.Weights = nil
					case "position":
						ref.Positions[1] = 3
					case "weight":
						ref.Weights[0] = -1
					case "id":
						ref.DocID = 99
						want = CodeInconsistent
					case "url":
						ref.URL = "/forged"
					case "word-count":
						ref.WordCount = 4
					}
					r, err := e.ResolveReference(context.Background(), ref)
					if err == nil {
						_, err = e.Fragment(context.Background(), r)
					}
					if CodeOf(err) != want || !reflect.DeepEqual(r, Result{}) || fetch.Fetched(fragment.Path()) != 0 || len(e.cache) != 0 || e.pending != nil || e.request != nil {
						t.Fatalf("%s: result %+v, error %v, fetches %v, cache %v", name, r, err, fetch.Requests, e.cache)
					}
					if name != "id" && name != "url" && name != "word-count" && len(fetch.Requests) != 0 {
						t.Fatalf("structural validation fetched records: %v", fetch.Requests)
					}
				})
			}
		})
	}
}

func TestDataCharacterizationCommitsAndOwnership(t *testing.T) {
	for _, columns := range []bool{false, true} {
		t.Run(map[bool]string{false: "index-v2", true: "prepare-v2"}[columns], func(t *testing.T) {
			e, fetch, ref, fragment := dataBaseline(t, columns)
			ctx := context.Background()
			r, err := e.ResolveReference(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			dataWantResult(t, r, ref.DocID, ref.Generation)
			residents := map[string]*cached{}
			leaf := format.KindQueryValues
			found := false
			for digest, c := range e.cache {
				residents[digest] = c
				found = found || c.desc.Kind == leaf
				if c.pending || (c.desc.Kind != format.KindDirectory && c.desc.Kind != leaf) {
					t.Fatalf("unexpected reference resident: %+v", c.desc)
				}
			}
			if !found || e.pending != nil || e.request != nil || fetch.Fetched(fragment.Path()) != 0 {
				t.Fatal("reference did not commit query records independently")
			}
			ref.Positions[0], ref.Weights[0] = 1, 99
			dataWantResult(t, r, ref.DocID, ref.Generation)
			copy := r.Reference()
			copy.Positions[0], copy.Weights[0] = 1, 88
			dataWantResult(t, r, ref.DocID, ref.Generation)
			saved := fetch.Files[fragment.Path()]
			bad := append([]byte(nil), saved...)
			bad[len(bad)-1] ^= 1
			fetch.Files[fragment.Path()] = bad
			fetch.Requests = nil
			f, err := e.Fragment(ctx, r)
			if f != nil || CodeOf(err) != format.CodeDigest || fetch.Fetched(fragment.Path()) != 1 || len(e.cache) != len(residents) || e.pending != nil || e.request != nil {
				t.Fatalf("corrupt fragment: %+v, %v, fetches %v", f, err, fetch.Requests)
			}
			for digest, c := range residents {
				if e.cache[digest] != c || c.pending || fetch.Fetched(c.desc.Path()) != 0 {
					t.Fatal("fragment failure removed or refetched committed query records")
				}
			}
			fetch.Files[fragment.Path()] = saved
			f, err = e.Fragment(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			dataWantFragment(t, f, ref.DocID)
			dataWantResult(t, r, ref.DocID, ref.Generation)
			if !e.Cached(fragment.Digest) || e.pending != nil || e.request != nil {
				t.Fatal("successful fragment did not commit separately")
			}
		})
	}
}

func TestDataCharacterizationTwoRefreshCheckpoints(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unchanged", true: "changed"}[changed], func(t *testing.T) {
			ctx := context.Background()
			base, head2 := twoGenerations(t)
			fetch := &snapshotRecordingFetcher{MapFetcher: base}
			start := time.Unix(0, 0)
			now, samples := start, 0
			e, err := OpenWith(ctx, fetch, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { samples++; return now }})
			if err != nil {
				t.Fatal(err)
			}
			ref := ResultReference{DocID: 1, URL: "/a", Profile: "en", WordCount: 3,
				Generation: e.head.Manifest.Digest, Positions: []uint32{0, 2}, Weights: []float64{0, 7}}
			fetch.Requests, fetch.calls = nil, nil
			samples = 0
			now = start.Add(time.Minute)
			fetch.after = func() {
				if fetch.Requests[len(fetch.Requests)-1] != "head.json" {
					now = start.Add(2 * time.Minute)
				}
			}
			r, err := e.ResolveReference(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			dataWantResult(t, r, 1, ref.Generation)
			if samples != 1 || base.Fetched("head.json") != 1 || e.opened != start.Add(time.Minute) || len(e.cache) == 0 {
				t.Fatal("first checkpoint did not refresh and commit query records")
			}
			fetch.after = nil
			if changed {
				base.Files["head.json"] = head2
			}
			fetch.Requests, fetch.calls = nil, nil
			f, err := e.Fragment(ctx, r)
			if samples != 2 || base.Fetched("head.json") != 1 || fetch.Requests[0] != "head.json" || e.opened != now {
				t.Fatalf("second checkpoint: samples %d, fetches %v", samples, fetch.Requests)
			}
			if changed {
				if f != nil || CodeOf(err) != CodeStaleResult || e.manifest.Revision != 2 || len(e.cache) != 0 ||
					!reflect.DeepEqual(fetch.Requests, []string{"head.json", e.head.Manifest.Path}) {
					t.Fatalf("changed generation: %+v, %v, fetches %v", f, err, fetch.Requests)
				}
			} else {
				if err != nil || e.manifest.Revision != 1 || base.Fetched(e.head.Manifest.Path) != 0 {
					t.Fatalf("unchanged generation: %v, fetches %v", err, fetch.Requests)
				}
				dataWantFragment(t, f, 1)
				dataWantResult(t, r, 1, ref.Generation)
				found := false
				for _, c := range e.cache {
					if c.desc.Kind == format.KindFragment {
						found = base.Fetched(c.desc.Path()) == 1
					}
				}
				if !found {
					t.Fatal("unchanged refresh did not fetch and commit the fragment")
				}
			}
		})
	}
}
