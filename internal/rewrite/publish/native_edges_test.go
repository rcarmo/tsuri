package publish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func TestNativeRejectsContextualForgeries(t *testing.T) {
	for _, mode := range []string{"posting-length", "posting-id", "member-id", "sort-id", "fragment-id", "fragment-url", "fragment-length", "values-id", "stats-id", "child-range", "nested-context"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, _, doc, opts := preparedEnvelope(t)
			doc.Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"section": {"all"}}, Sorts: map[string]analysis.SortValue{"number": {Type: analysis.SortNumber, Value: "1"}}}
			p, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
			if err != nil {
				t.Fatal(err)
			}
			v := nativeView(t, s, p)
			objects := map[format.Descriptor][]byte{}
			fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
				if raw, ok := objects[d]; ok {
					return raw, nil
				}
				return s.Fetch(ctx, d)
			}
			store := func(r format.Record) format.Descriptor {
				raw, d, err := format.Encode(r)
				if err != nil {
					t.Fatal(err)
				}
				objects[d] = raw
				return d
			}
			rows := func(c tree.Collection, r format.Root) []any {
				out := []any{}
				err := tree.Walk(ctx, fetch, c, r, nil, func(item tree.Item) (bool, error) {
					value, err := c.Value(item)
					out = append(out, value)
					return true, err
				})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			makeRoot := func(c tree.Collection, values []any) format.Root {
				items := make([]tree.Item, len(values))
				for i, value := range values {
					var err error
					items[i], err = c.Item(value)
					if err != nil {
						t.Fatal(err)
					}
				}
				r, err := tree.Build(ctx, c, items)
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range r.Objects {
					objects[o.Descriptor] = o.Stored
				}
				return r.Root
			}
			profile := &p.Manifest.Profiles[0]
			switch mode {
			case "posting-length", "posting-id", "nested-context":
				c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en", Field: "body"}}
				terms := rows(c, profile.Fields[0].Terms)
				term := terms[0].(format.Term)
				if mode == "posting-length" {
					term.Body.Postings[0].WordCount++
				} else if mode == "posting-id" {
					term.Body.Postings[0].DocDelta = 99
				} else {
					posting := term.Body.Postings[0]
					pc := tree.Collection{Role: format.RolePostings, Context: format.Context{Profile: "en", Field: "title", Key: term.Key}}
					term.Body = format.PostingBody{Chunked: true, Root: makeRoot(pc, []any{posting})}
				}
				terms[0] = term
				profile.Fields[0].Terms = makeRoot(c, terms)
			case "member-id":
				c := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}
				values := rows(c, profile.Filters)
				row := values[0].(format.Membership)
				row.Body.Docs[0] = 99
				values[0] = row
				profile.Filters = makeRoot(c, values)
			case "sort-id":
				sort := &profile.Sorts[0]
				c := tree.Collection{Role: format.RoleSorts, SortType: sort.Type, Context: format.Context{Profile: "en", Field: sort.Field}}
				values := rows(c, sort.Root)
				row := values[0].(format.SortRow)
				row.DocDelta = 99
				values[0] = row
				sort.Root = makeRoot(c, values)
			case "fragment-id", "fragment-url", "fragment-length", "values-id":
				c := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: "en"}}
				values := rows(c, profile.Values)
				row := values[0].(format.ValueRow)
				if mode == "values-id" {
					row.DocDelta = 99
				} else {
					raw, err := fetch(ctx, row.Fragment)
					if err != nil {
						t.Fatal(err)
					}
					record, err := format.DecodeRecord(raw, row.Fragment, format.Context{})
					if err != nil {
						t.Fatal(err)
					}
					f := record.(*format.Fragment)
					if mode == "fragment-id" {
						f.DocID = 99
					} else if mode == "fragment-url" {
						f.URL = "/forged"
					} else {
						f.Spans = f.Spans[:1]
					}
					row.Fragment = store(*f)
				}
				values[0] = row
				profile.Values = makeRoot(c, values)
			case "stats-id":
				c := tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(profile.Fields)), Context: format.Context{Profile: "en"}}
				values := rows(c, profile.Stats)
				row := values[0].(format.StatRow)
				row.DocDelta = 99
				values[0] = row
				profile.Stats = makeRoot(c, values)
			case "child-range":
				profile.Values.Entries[0].Low = format.IDKey(99)
				profile.Values.Entries[0].High = format.IDKey(99)
			}
			v.Manifest = p.Manifest
			raw, d, err := format.Encode(p.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			v.Head.Manifest = format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}
			read := v.Read
			v.Read = func(ctx context.Context, path string, limit uint32) ([]byte, error) {
				if path == d.Path() {
					return raw, nil
				}
				return read(ctx, path, limit)
			}
			v.Fetch = fetch
			if err = VerifyCandidate(ctx, v); err == nil {
				t.Fatal("contextual forgery accepted")
			}
		})
	}
}

func TestNativeFailureOwnership(t *testing.T) {
	ctx := context.Background()
	s, p, _, _ := preparedEnvelope(t)
	v := nativeView(t, s, p)
	before, err := format.CanonicalCBOR(p.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, reader := range []string{"read", "fetch"} {
		t.Run(reader, func(t *testing.T) {
			calls := 0
			value := v
			fail := func() error {
				calls++
				if calls == 2 {
					return protocolFault
				}
				return nil
			}
			if reader == "read" {
				value.Read = func(ctx context.Context, path string, limit uint32) ([]byte, error) {
					if err := fail(); err != nil {
						return nil, err
					}
					return v.Read(ctx, path, limit)
				}
			} else {
				value.Fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
					if err := fail(); err != nil {
						return nil, err
					}
					return v.Fetch(ctx, d)
				}
			}
			if err := VerifyCandidate(ctx, value); !errors.Is(err, protocolFault) {
				t.Fatal("injected failure lost", err)
			}
			after, err := format.CanonicalCBOR(p.Manifest)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("failure mutated input", err)
			}
			if err := VerifyCandidate(ctx, v); err != nil {
				t.Fatal("retry", err)
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := VerifyCandidate(cancelled, v); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNativeValidTransitions(t *testing.T) {
	ctx := context.Background()
	s, p, a, opts := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	now := time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC)
	nativeCommit(t, s, p, h, now)
	opts.Client = nil
	b := a
	b.SourceKey = "b"
	b.URL = "/b"
	for step := 0; step < 7; step++ {
		change := build.ChangeSet{}
		switch step {
		case 0:
			a.Title = "replacement"
			change.Changes = []build.Change{{Upsert: &a}, {Upsert: &b}}
		case 1:
			a.Extraction.Fields = &analysis.Fields{Meta: map[string]string{"description": "alpha gamma"}, Filters: map[string][]string{"section": {"notes", "work"}}, Sorts: map[string]analysis.SortValue{"number": {Type: analysis.SortNumber, Value: "7"}}}
			change.Changes = []build.Change{{Upsert: &a}}
		case 2:
			opts.Config.Metadata = []string{"description"}
			change.Complete = true
			change.Changes = []build.Change{{Upsert: &a}, {Upsert: &b}}
		case 3:
			var err error
			a.Extraction, err = analysis.ExtractText("gamma delta", "pt", 24)
			if err != nil {
				t.Fatal(err)
			}
			change.Changes = []build.Change{{Upsert: &a}}
		case 4:
			change.Changes = []build.Change{{Upsert: &a}}
		case 5:
			change.Changes = []build.Change{{Remove: "b"}}
		case 6:
			change.Complete = true
		}
		next, err := build.Prepare(ctx, s, change, opts)
		if err != nil {
			t.Fatal("prepare", step, err)
		}
		if next.Unchanged {
			continue
		}
		now = now.Add(time.Minute)
		nativeCommit(t, s, next, h, now)
		if _, err = search.Verify(ctx, nativeFetcher(func(ctx context.Context, path string, limit int64) ([]byte, error) {
			if path == "head.json" {
				v, e := h.Head(ctx)
				return v.Bytes, e
			}
			return h.Read(ctx, path, uint32(limit))
		})); err != nil {
			t.Fatal("full oracle", step, err)
		}
	}
}

func TestNativeVisibleFailureAndRollback(t *testing.T) {
	ctx := context.Background()
	s, p, doc, opts := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	now := time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC)
	nativeCommit(t, s, p, h, now)
	opts.Client = nil
	doc.Title = "replacement"
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	fail := Options{Verify: func(ctx context.Context, v Candidate) error {
		fetch := v.Fetch
		v.Fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
			if d.Kind == format.KindFragment {
				return nil, protocolFault
			}
			return fetch(ctx, d)
		}
		return VerifyCandidate(ctx, v)
	}}
	if _, err = Publish(ctx, s, h, next, fail); state.CodeOf(err) != "verification" || !errors.Is(err, protocolFault) {
		t.Fatal("visible failure", err)
	}
	phase(t, s, state.PhaseVisible)
	if _, err = Publish(ctx, s, h, next, Options{Verify: VerifyCandidate}); state.CodeOf(err) != state.CodeBlocked {
		t.Fatal("unverified publication not blocked", err)
	}
	if err = Rollback(ctx, s, h); err != nil {
		t.Fatal(err)
	}
	root, err := s.Root(ctx)
	if err != nil || root.Pointer.Manifest != p.Pointer.Manifest {
		t.Fatal("rollback changed private root", err)
	}
	nativeCommit(t, s, next, h, now.Add(time.Minute))
}

func FuzzNativeCandidate(f *testing.F) {
	for _, seed := range []string{"alpha beta", "gamma", "vulnerável 😀", "", "one two three four"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) || len(text) > 256 {
			return
		}
		ctx := context.Background()
		extraction, err := analysis.ExtractText(text, "en", 24)
		if err != nil {
			t.Skip()
		}
		g, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "native-fuzz", Revision: 1}, []index.Document{{ID: 2147483647, URL: "/a", Title: "Title", Extraction: extraction}})
		if err != nil {
			t.Fatal(err)
		}
		objects := map[format.Descriptor][]byte{}
		for _, o := range g.Objects {
			objects[o.Descriptor] = o.Stored
		}
		manifest := g.Manifest
		manifest.Profiles = append([]format.Profile(nil), g.Manifest.Profiles...)
		manifest.Profiles[0].Fields = append([]format.Field(nil), g.Manifest.Profiles[0].Fields...)
		manifest.Profiles[0].Fields[0].TotalWords++
		raw, d, err := format.Encode(manifest)
		if err != nil {
			t.Fatal(err)
		}
		v := Candidate{Manifest: manifest, Head: format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}}, Read: func(_ context.Context, path string, _ uint32) ([]byte, error) {
			if path == d.Path() {
				return raw, nil
			}
			return nil, protocolFault
		}, Fetch: func(_ context.Context, d format.Descriptor) ([]byte, error) { return objects[d], nil }}
		if err = VerifyCandidate(ctx, v); err == nil {
			t.Fatal("forged field total accepted")
		}
		manifest = g.Manifest
		raw, d, err = format.Encode(manifest)
		if err != nil {
			t.Fatal(err)
		}
		v.Manifest = manifest
		v.Head.Manifest = format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}
		if err = VerifyCandidate(ctx, v); err != nil {
			t.Fatal("valid native generation", err)
		}
	})
}

func TestNativeChunkedNestedLocality(t *testing.T) {
	ctx := context.Background()
	text, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	text.Fields = &analysis.Fields{Filters: map[string][]string{"section": {"all"}}}
	docs := make([]index.Document, 5000)
	for i := range docs {
		docs[i] = index.Document{ID: uint32(i), URL: fmt.Sprintf("/%04d", i), Title: "Title", Extraction: text}
	}
	opts := index.GenerationOptions{Lineage: "nested-locality", Revision: 1}
	old, err := index.BuildGeneration(ctx, opts, docs)
	if err != nil {
		t.Fatal(err)
	}
	opts.Revision = 2
	changed, err := analysis.ExtractText("gamma delta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	changed.Fields = &analysis.Fields{Filters: map[string][]string{"section": {"other"}}}
	docs[2500].Extraction = changed
	next, err := index.BuildGeneration(ctx, opts, docs)
	if err != nil {
		t.Fatal(err)
	}
	prior := map[format.Descriptor]bool{}
	objects := map[format.Descriptor][]byte{}
	for _, o := range old.Objects {
		prior[o.Descriptor] = true
		objects[o.Descriptor] = o.Stored
	}
	for _, o := range next.Objects {
		objects[o.Descriptor] = o.Stored
	}
	encode := func(m format.Manifest) (format.Head, []byte) {
		raw, d, err := format.Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		return format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}}, raw
	}
	parent, parentRaw := encode(old.Manifest)
	head, raw := encode(next.Manifest)
	reads := map[format.Kind]int{}
	v := Candidate{Head: head, Manifest: next.Manifest, Parent: &parent, Read: func(_ context.Context, path string, _ uint32) ([]byte, error) {
		if path == head.Manifest.Path {
			return raw, nil
		}
		if path == parent.Manifest.Path {
			return parentRaw, nil
		}
		return nil, protocolFault
	}, Fetch: func(_ context.Context, d format.Descriptor) ([]byte, error) {
		reads[d.Kind]++
		if prior[d] && (d.Kind == format.KindMemberChunk || d.Kind == format.KindPostingChunk || d.Kind == format.KindFragment) {
			return nil, fmt.Errorf("unchanged nested payload fetched %s", d.Path())
		}
		return objects[d], nil
	}}
	if err = VerifyCandidate(ctx, v); err != nil {
		t.Fatal(err)
	}
	if reads[format.KindMemberChunk] == 0 || reads[format.KindPostingChunk] == 0 || reads[format.KindFragment] != 1 {
		t.Fatal("nested paths not exercised", reads)
	}
	t.Log("5000 documents changed nested reads", reads)
}

func TestNativeProfileMoveReusesFragment(t *testing.T) {
	ctx := context.Background()
	s, p, doc, opts := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	nativeCommit(t, s, p, h, time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC))
	opts.Client = nil
	doc.Extraction.Language = "pt"
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range next.Public {
		if o.Descriptor.Kind == format.KindFragment {
			t.Fatal("move emitted unchanged fragment")
		}
	}
	r, err := Publish(ctx, s, h, next, Options{Verify: func(ctx context.Context, v Candidate) error {
		fetch := v.Fetch
		v.Fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
			if d.Kind == format.KindFragment {
				return nil, fmt.Errorf("profile move fetched unchanged fragment")
			}
			return fetch(ctx, d)
		}
		return VerifyCandidate(ctx, v)
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); err != nil {
		t.Fatal(err)
	}
}
