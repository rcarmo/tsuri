package search

import (
	"context"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestFieldVerifyCompleteClosure(t *testing.T) {
	e, f := fieldQueryFixture(t)
	paths, err := e.verifyColumns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range paths {
		got[p] = true
	}
	var check func(format.Descriptor)
	check = func(d format.Descriptor) {
		if !got[d.Path()] {
			t.Fatalf("A-SC029-031 field closure omits %s", d.Path())
		}
		r, err := format.DecodeRecord(d, f.Files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for _, en := range dir.Entries {
				check(en.Descriptor())
			}
		}
		if hot, ok := r.(*format.PostingsRoot); ok {
			check(hot.Blocks.Descriptor())
		}
	}
	for _, field := range e.manifest.Languages[0].Fields {
		check(field.QueryStats)
		if field.Postings != (format.Descriptor{}) {
			check(field.Postings)
		}
	}
}

func TestFieldVerifyEmptyAndSparseMetadata(t *testing.T) {
	sink := build.MemorySink{}
	var changes []build.Change
	for i, text := range []string{`<html lang="en"><body data-tsuri-meta="description:!!!">heron</body></html>`, `<html lang="en"><body>marsh</body></html>`} {
		name := string(rune('a' + i))
		e, err := analysis.ExtractHTML(name, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: name, URL: "/" + name, Extraction: e}})
	}
	p, err := build.Prepare(context.Background(), state.New("field-empty", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), changes, sink, build.WithSearchableFields([]string{"description"}))
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	var metadata *format.FieldRoot
	for i := range m.Languages[0].Fields {
		if field := &m.Languages[0].Fields[i]; field.Name == "meta:description" {
			metadata = field
		}
	}
	if metadata == nil || metadata.Documents != 1 || metadata.TotalWords != 0 || metadata.Postings != (format.Descriptor{}) || metadata.QueryStats == (format.Descriptor{}) {
		t.Fatalf("A-SC029-033 punctuation metadata root: %+v", metadata)
	}
	members := map[uint32]uint32{}
	var inspectStats func(format.Descriptor)
	inspectStats = func(d format.Descriptor) {
		r, err := format.DecodeRecord(d, sink[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch r := r.(type) {
		case *format.Directory:
			for _, entry := range r.Entries {
				inspectStats(entry.Descriptor())
			}
		case *format.QueryStats:
			if r.Profile != "en" || len(r.Docs) != len(r.WordCounts) {
				t.Fatalf("A-SC029-033 invalid metadata stats: %+v", r)
			}
			for i, id := range r.Docs {
				if _, duplicate := members[id]; duplicate {
					t.Fatalf("A-SC029-033 duplicate metadata member %d", id)
				}
				members[id] = r.WordCounts[i]
			}
		default:
			t.Fatalf("A-SC029-033 unexpected stats record %T", r)
		}
	}
	inspectStats(metadata.QueryStats)
	if !reflect.DeepEqual(members, map[uint32]uint32{0: 0}) {
		t.Fatalf("A-SC029-033 metadata membership/lengths: %v", members)
	}
	h, err := format.DecodeHead(p.Head)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{fetcher: &MapFetcher{Files: sink}, manifest: m, head: h, cache: map[string]*cached{}}
	e.opt.SnapshotLifetime = 1 << 62
	e.opened = time.Now()
	if _, err := e.verifyColumns(context.Background()); err != nil {
		t.Fatalf("A-SC029-033 empty/sparse fields: %v", err)
	}
}

func TestFieldVerifyCancelledAndRetry(t *testing.T) {
	e, _ := fieldQueryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if paths, err := e.verifyColumns(ctx); err == nil || paths != nil || len(e.cache) != 0 || e.pending != nil {
		t.Fatalf("cancelled field verification: paths=%v err=%v", paths, err)
	}
	if paths, err := e.verifyColumns(context.Background()); err != nil || len(paths) == 0 {
		t.Fatalf("field verification retry: %v", err)
	}
}

func TestFieldVerifyRejectsCorruptUnusedTrees(t *testing.T) {
	for _, mode := range []string{"field-total", "field-count", "field-length", "posting-length", "missing-field-root", "empty-title-membership", "hot-df", "fragment-field-length"} {
		t.Run(mode, func(t *testing.T) {
			e, f := fieldQueryFixture(t)
			field := &e.manifest.Languages[0].Fields[1]
			switch mode {
			case "field-total":
				field.TotalWords++
			case "field-count":
				field.Documents++
			case "missing-field-root":
				delete(f.Files, field.QueryStats.Path())
			case "empty-title-membership":
				field.Name = "meta:absent"
			default:
				root := field.QueryStats
				kind := format.KindQueryStats
				if mode == "posting-length" || mode == "hot-df" {
					root = field.Postings
					kind = format.KindPostings
				}
				if mode == "fragment-field-length" {
					root = *e.manifest.Languages[0].FragmentRefs
					kind = format.KindFragmentRefs
				}
				var rewrite func(format.Descriptor) format.Descriptor
				changed := false
				rewrite = func(d format.Descriptor) format.Descriptor {
					r, err := format.DecodeRecord(d, f.Files[d.Path()])
					if err != nil {
						t.Fatal(err)
					}
					if dir, ok := r.(*format.Directory); ok {
						for i, en := range dir.Entries {
							if changed {
								break
							}
							child := rewrite(en.Descriptor())
							dir.Entries[i].Digest, dir.Entries[i].StoredSize, dir.Entries[i].DecodedSize = child.Digest, child.StoredSize, child.DecodedSize
						}
					} else if q, ok := r.(*format.QueryStats); ok && kind == format.KindQueryStats {
						q.WordCounts[0]++
						changed = true
					} else if q, ok := r.(*format.PostingsLeaf); ok && kind == format.KindPostings {
						q.Terms[0].Docs[0].WordCount++
						changed = true
					} else if q, ok := r.(*format.PostingsRoot); ok {
						if mode == "hot-df" {
							q.DF++
							changed = true
						} else {
							child := rewrite(q.Blocks.Descriptor())
							q.Blocks.Digest, q.Blocks.StoredSize, q.Blocks.DecodedSize = child.Digest, child.StoredSize, child.DecodedSize
						}
					} else if q, ok := r.(*format.FragmentRefs); ok {
						d := format.Descriptor{Kind: format.KindFragment, Digest: q.Digests[0], StoredSize: q.StoredSizes[0], DecodedSize: q.DecodedSizes[0]}
						child := rewrite(d)
						q.Digests[0], q.StoredSizes[0], q.DecodedSizes[0] = child.Digest, child.StoredSize, child.DecodedSize
					} else if q, ok := r.(*format.Fragment); ok {
						q.Title = "changed title length"
						changed = true
					}
					bytes, desc, err := format.Encode(r)
					if err != nil {
						t.Fatal(err)
					}
					f.Files[desc.Path()] = bytes
					return desc
				}
				updated := rewrite(root)
				if !changed {
					t.Fatal("fixture changed no leaf")
				}
				if mode == "posting-length" || mode == "hot-df" {
					field.Postings = updated
				} else if mode == "fragment-field-length" {
					e.manifest.Languages[0].FragmentRefs = &updated
				} else {
					field.QueryStats = updated
				}
			}
			before := map[string]*cached{}
			for key, v := range e.cache {
				before[key] = v
			}
			paths, err := e.verifyColumns(context.Background())
			if err == nil || paths != nil || !reflect.DeepEqual(e.cache, before) || e.pending != nil {
				t.Fatalf("A-SC029-032 admitted %s: paths=%v err=%v cache=%d", mode, paths, err, len(e.cache))
			}
		})
	}
}
