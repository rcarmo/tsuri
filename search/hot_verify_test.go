package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-021: construct columns/fragments explicitly, not through a builder.
func hotVerifyFixture(t *testing.T) (*Engine, map[string][]byte, format.Descriptor) {
	t.Helper()
	m, files, last := hotMatcherFixture(t, 0)
	e := m.e
	e.end(nil)
	var ids = []uint32{8, 4294967295}
	var deltas = []uint32{8, 4294967287}
	q := boundaryEncode(t, files, &format.QueryValues{Profile: "en", Docs: deltas, URLs: []string{"/eight", "/max"}, WordCounts: []uint32{8, 8}})
	qr := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{boundaryEntry(q, "0000000008", "4294967295")}})
	refs := &format.FragmentRefs{Profile: "en", Docs: deltas}
	for i, id := range ids {
		f := &format.Fragment{DocID: id, URL: []string{"/eight", "/max"}[i], Text: "abcdefgh"}
		for p := uint32(0); p < 8; p++ {
			f.Spans = append(f.Spans, format.Span{Start: p, End: p + 1})
		}
		d := boundaryEncode(t, files, f)
		refs.Digests = append(refs.Digests, d.Digest)
		refs.StoredSizes = append(refs.StoredSizes, d.StoredSize)
		refs.DecodedSizes = append(refs.DecodedSizes, d.DecodedSize)
	}
	ref := boundaryEncode(t, files, refs)
	rr := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{boundaryEntry(ref, "0000000008", "4294967295")}})
	e.manifest.Languages[0].QueryValues = &qr
	e.manifest.Languages[0].FragmentRefs = &rr
	e.head = format.Head{Manifest: format.FileRef{Path: "manifests/fixture.json"}}
	return e, files, last
}

func TestHotVerifyCompleteClosure(t *testing.T) {
	e, files, _ := hotVerifyFixture(t)
	paths, err := e.verifyColumns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	if len(set) != len(files)+2 {
		t.Fatalf("paths%d files%d", len(set), len(files))
	}
	for p := range files {
		if !set[p] {
			t.Fatalf("missing reachable object %s", p)
		}
	}
}

func TestHotVerifyLateBlockFailures(t *testing.T) {
	for _, mode := range []string{"missing", "digest", "word count", "foreign doc", "DF"} {
		t.Run(mode, func(t *testing.T) {
			e, files, last := hotVerifyFixture(t)
			code := CodeInconsistent
			if mode == "missing" {
				delete(files, last.Path())
				code = CodeFetch
			} else if mode == "digest" {
				b := append([]byte(nil), files[last.Path()]...)
				b[len(b)-1] ^= 1
				files[last.Path()] = b
				code = format.CodeDigest
			} else {
				// Rewrite only explicitly selected closure objects and their ancestor identities.
				r, err := format.DecodeRecord(e.manifest.Languages[0].Postings, files[e.manifest.Languages[0].Postings.Path()])
				if err != nil {
					t.Fatal(err)
				}
				outer := r.(*format.Directory)
				r, err = format.DecodeRecord(outer.Entries[0].Descriptor(), files[outer.Entries[0].Descriptor().Path()])
				if err != nil {
					t.Fatal(err)
				}
				root := r.(*format.PostingsRoot)
				if mode == "DF" {
					root.DF = 1
				} else {
					r, err = format.DecodeRecord(root.Blocks.Descriptor(), files[root.Blocks.Descriptor().Path()])
					if err != nil {
						t.Fatal(err)
					}
					dir := r.(*format.Directory)
					r, err = format.DecodeRecord(last, files[last.Path()])
					if err != nil {
						t.Fatal(err)
					}
					leaf := r.(*format.PostingsLeaf)
					if mode == "word count" {
						leaf.Terms[0].Docs[0].WordCount = 9
					} else {
						leaf.Terms[0].Docs[0].DocDelta = 10
					}
					d := boundaryEncode(t, files, leaf)
					low := "4294967295"
					if mode == "foreign doc" {
						low = "0000000010"
					}
					dir.Entries[1] = boundaryEntry(d, low, low)
					d = boundaryEncode(t, files, dir)
					root.Blocks = format.PostingsDirectory{Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
				}
				d := boundaryEncode(t, files, root)
				outer.Entries[0] = boundaryEntry(d, "run", "run")
				e.manifest.Languages[0].Postings = boundaryEncode(t, files, outer)
			}
			paths, err := e.verifyColumns(context.Background())
			if err == nil || CodeOf(err) != code || paths != nil {
				t.Fatalf("paths%v error%v;want%s", paths, err, code)
			}
			stats := e.CacheStats()
			if stats.PendingObjects != 0 || stats.ResidentObjects != 0 {
				t.Fatalf("failed closure retained cache %+v", stats)
			}
		})
	}
}
