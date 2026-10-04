package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"gitea.local/rcarmo/tsuri/index"
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func columnPlan(t *testing.T, termless bool) (*build.Plan, build.MemorySink, *format.Manifest) {
	t.Helper()
	st := state.New("columns", build.Defaults(state.Options{DocsPerLeaf: 2, Fanout: 2}))
	st.NextID = math.MaxUint32 - 1
	body := `<html lang="en"><body data-tsuri-filter="tag:marsh" data-tsuri-sort="rank:2"><p>heron egret</p></body></html>`
	if termless {
		body = `<html lang="en"><body data-tsuri-filter="tag:marsh" data-tsuri-sort="rank:2"></body></html>`
	}
	ex, err := analysis.ExtractHTML("a", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), st, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ex}}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	return p, sink, m
}

func TestColumnCandidateRootsAndTermlessProfiles(t *testing.T) {
	for _, termless := range []bool{false, true} {
		p, sink, m := columnPlan(t, termless)
		if m.Schema != format.ColumnManifestSchema || m.Documents != (format.Descriptor{}) {
			t.Fatal("not a column manifest")
		}
		if termless && m.Languages[0].Postings != (format.Descriptor{}) {
			t.Fatal("termless profile has postings")
		}
		if err := checkCandidate(p, m, sink, nil); err != nil {
			t.Fatal(err)
		}
		mutations := map[string]func(*format.Manifest){
			"sort roots":      func(m *format.Manifest) { m.Languages[0].SortValues = nil },
			"query root":      func(m *format.Manifest) { m.Languages[0].QueryValues = m.Languages[0].FragmentRefs },
			"reference root":  func(m *format.Manifest) { m.Languages[0].FragmentRefs = m.Languages[0].QueryValues },
			"counts":          func(m *format.Manifest) { m.Languages[0].Documents++ },
			"words":           func(m *format.Manifest) { m.Languages[0].TotalWords++ },
			"missing profile": func(m *format.Manifest) { m.Languages = nil },
		}
		for name, mutate := range mutations {
			t.Run(name, func(t *testing.T) {
				copy := *m
				copy.Languages = append([]format.LanguageRoot(nil), m.Languages...)
				mutate(&copy)
				if err := checkCandidate(p, &copy, sink, nil); CodeOf(err) != CodeInvalidPlan {
					t.Fatalf("accepted mutation: %v", err)
				}
			})
		}
	}
}

func TestColumnVerificationClosureAndFailure(t *testing.T) {
	for _, termless := range []bool{false, true} {
		p, sink, m := columnPlan(t, termless)
		files := map[string][]byte{"head.json": p.Head}
		for path, b := range sink {
			files[path] = b
		}
		paths, err := search.Verify(context.Background(), &search.MapFetcher{Files: files})
		if err != nil {
			t.Fatal(err)
		}
		reached := map[string]bool{}
		for _, path := range paths {
			reached[path] = true
		}
		for path := range p.Candidate.Inventory {
			if !reached[path] {
				t.Errorf("closure omits %s", path)
			}
		}
		// Removing even a lazy reference leaf must fail without returning a partial closure.
		root := *m.Languages[0].FragmentRefs
		r, err := format.DecodeRecord(root, files[root.Path()])
		if err != nil {
			t.Fatal(err)
		}
		en := r.(*format.Directory).Entries[0]
		for en.Kind == format.KindDirectory {
			r, err = format.DecodeRecord(en.Descriptor(), files[en.Descriptor().Path()])
			if err != nil {
				t.Fatal(err)
			}
			en = r.(*format.Directory).Entries[0]
		}
		delete(files, en.Descriptor().Path())
		paths, err = search.Verify(context.Background(), &search.MapFetcher{Files: files})
		if err == nil || paths != nil {
			t.Fatalf("failure returned partial closure: %v %v", paths, err)
		}
	}
}

// Replace a one-row column with a freshly encoded, internally valid tree.
// This distinguishes cross-table checks from codec/digest checks.
func replaceColumn(t *testing.T, files map[string][]byte, old format.Descriptor, mutate func(format.Record)) format.Descriptor {
	t.Helper()
	r, err := format.DecodeRecord(old, files[old.Path()])
	if err != nil {
		t.Fatal(err)
	}
	en := r.(*format.Directory).Entries[0]
	for en.Kind == format.KindDirectory {
		r, err = format.DecodeRecord(en.Descriptor(), files[en.Descriptor().Path()])
		if err != nil {
			t.Fatal(err)
		}
		en = r.(*format.Directory).Entries[0]
	}
	r, err = format.DecodeRecord(en.Descriptor(), files[en.Descriptor().Path()])
	if err != nil {
		t.Fatal(err)
	}
	mutate(r)
	b, d, err := format.Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	files[d.Path()] = b
	var ids []uint32
	switch r := r.(type) {
	case *format.QueryValues:
		ids = format.ColumnIDs(r.Docs)
	case *format.FragmentRefs:
		ids = format.ColumnIDs(r.Docs)
	case *format.SortValues:
		ids = format.ColumnIDs(r.Docs)
	}
	b, root, err := format.Encode(&format.Directory{Entries: []format.DirEntry{{Low: index.DocKey(ids[0]), High: index.DocKey(ids[len(ids)-1]), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}}})
	if err != nil {
		t.Fatal(err)
	}
	files[root.Path()] = b
	return root
}

func TestColumnVerificationCrossTableChecks(t *testing.T) {
	cases := map[string]func(*testing.T, map[string][]byte, *format.Manifest){
		"URL versus fragment": func(t *testing.T, f map[string][]byte, m *format.Manifest) {
			d := replaceColumn(t, f, *m.Languages[0].QueryValues, func(r format.Record) { r.(*format.QueryValues).URLs[0] = "/wrong" })
			m.Languages[0].QueryValues = &d
		},
		"length versus postings": func(t *testing.T, f map[string][]byte, m *format.Manifest) {
			d := replaceColumn(t, f, *m.Languages[0].QueryValues, func(r format.Record) { r.(*format.QueryValues).WordCounts[0]++ })
			m.Languages[0].QueryValues = &d
			m.Languages[0].TotalWords++
		},
		"foreign reference": func(t *testing.T, f map[string][]byte, m *format.Manifest) {
			d := replaceColumn(t, f, *m.Languages[0].FragmentRefs, func(r format.Record) { r.(*format.FragmentRefs).Docs[0]-- })
			m.Languages[0].FragmentRefs = &d
		},
		"foreign sort": func(t *testing.T, f map[string][]byte, m *format.Manifest) {
			d := replaceColumn(t, f, m.Languages[0].SortValues["rank"], func(r format.Record) { r.(*format.SortValues).Docs[0]-- })
			m.Languages[0].SortValues["rank"] = d
		},
		"sort type": func(t *testing.T, f map[string][]byte, m *format.Manifest) {
			d := replaceColumn(t, f, m.Languages[0].SortValues["rank"], func(r format.Record) { r.(*format.SortValues).Type = format.SortTypeString })
			m.Languages[0].SortValues["rank"] = d
		},
		"missing facet tree": func(t *testing.T, f map[string][]byte, m *format.Manifest) { m.Languages[0].Filters = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			_, sink, m := columnPlan(t, false)
			files := map[string][]byte{}
			for path, b := range sink {
				files[path] = b
			}
			mutate(t, files, m)
			b, err := format.EncodeJSON(m)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(b)
			digest := hex.EncodeToString(sum[:])
			ref := format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(b))}
			files[ref.Path] = b
			paths, err := search.VerifyManifest(context.Background(), &search.MapFetcher{Files: files}, ref)
			if err == nil || paths != nil {
				t.Fatalf("accepted inconsistent columns or returned partial closure: %v %v", paths, err)
			}
		})
	}
}
