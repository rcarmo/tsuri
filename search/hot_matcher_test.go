package search

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-020: literal logical postings, transported through format only.
func hotMatcherFixture(t *testing.T, budget int64) (*matcher, map[string][]byte, format.Descriptor) {
	t.Helper()
	files := map[string][]byte{}
	put := func(r format.Record) format.Descriptor {
		b, d, err := format.Encode(r)
		if err != nil {
			t.Fatal(err)
		}
		files[d.Path()] = b
		return d
	}
	var entries []format.DirEntry
	var last format.Descriptor
	for _, v := range []struct {
		id             uint32
		bound, surface string
	}{{8, "0000000008", "running"}, {4294967295, "4294967295", "runs"}} {
		leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{{Key: "run", Surfaces: []string{v.surface}, Docs: []format.DocPosting{{DocDelta: v.id, WordCount: 8, Runs: []format.Run{{Weight: 24, Positions: []uint32{1}}}}}}}}
		last = put(leaf)
		entries = append(entries, boundaryEntry(last, v.bound, v.bound))
	}
	blocks := put(&format.Directory{Entries: entries})
	root := put(&format.PostingsRoot{Analyser: analysis.AnalyserVersion, Profile: "en", Key: "run", DF: 2, Blocks: format.PostingsDirectory{Kind: blocks.Kind, Digest: blocks.Digest, StoredSize: blocks.StoredSize, DecodedSize: blocks.DecodedSize}})
	// Independently encode the outer directory array, not via a builder.
	raw := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 2, 0x81, 0x81, 0x86, 0x63, 'r', 'u', 'n', 0x63, 'r', 'u', 'n', 9, 0x78, 0x40}
	raw = append(raw, []byte(root.Digest)...)
	appendUint := func(n uint32) {
		if n < 24 {
			raw = append(raw, byte(n))
		} else if n <= 255 {
			raw = append(raw, 0x18, byte(n))
		} else if n <= 65535 {
			raw = append(raw, 0x19, byte(n>>8), byte(n))
		} else {
			raw = append(raw, 0x1a, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		}
	}
	appendUint(root.StoredSize)
	appendUint(root.DecodedSize)
	// Reuse CBOR-independent gzip transport from codec fixture.
	outer, stored := hotMatcherStore(t, raw)
	files[outer.Path()] = stored
	lang := format.LanguageRoot{Profile: "en", Documents: 2, TotalWords: 16, Postings: outer}
	e := &Engine{manifest: &format.Manifest{Schema: "tsuri-manifest-v3", Analyser: analysis.AnalyserVersion, Languages: []format.LanguageRoot{lang}}, fetcher: &MapFetcher{Files: files}, cache: map[string]*cached{}, opt: Options{CacheBytes: budget}}
	e.begin()
	return &matcher{e: e, lang: lang, terms: map[string]*format.TermPostings{}, words: map[uint32]uint32{}}, files, last
}

func hotMatcherStore(t *testing.T, raw []byte) (format.Descriptor, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	stored := buf.Bytes()
	sum := sha256.Sum256(stored)
	return format.Descriptor{Kind: format.KindDirectory, Digest: hex.EncodeToString(sum[:]), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}, stored
}

func TestHotMatcherExactAndPrefix(t *testing.T) {
	for _, budget := range []int64{-1, 1, 2048} {
		for _, tc := range []struct {
			query   string
			weights []float64
		}{{"run", []float64{24, 24}}, {"ru*", []float64{48.0 / 7, 12}}, {"runn*", []float64{96.0 / 7, 0}}} {
			t.Run(tc.query+fmtBudget(budget), func(t *testing.T) {
				m, _, _ := hotMatcherFixture(t, budget)
				c := parseQuery(tc.query, "en")[0]
				units, err := m.units(context.Background(), c)
				if err != nil {
					t.Fatal(err)
				}
				want := hits{}
				for i, id := range []uint32{8, 4294967295} {
					if tc.weights[i] > 0 {
						want.add(id, 1, hit{value: tc.weights[i]})
					}
				}
				if len(units) != 1 || len(units[0]) != len(want) {
					t.Fatalf("units%v want%v", units, want)
				}
				for id, positions := range want {
					got := units[0][id]
					if len(got) != len(positions) {
						t.Fatalf("doc%d positions%v want%v", id, got, positions)
					}
					for _, occurrence := range positions {
						pos, w := occurrence.position, occurrence.counted()
						g, ok := got.lookup(pos)
						if !ok || g.variant != w.variant || math.IsNaN(g.value) || math.Abs(g.value-w.value) > 1e-12 {
							t.Fatalf("doc%d position%d hit%v want%v", id, pos, g, w)
						}
					}
				}
				if _, ok := m.terms["run"]; ok {
					t.Fatal("hot decoded term retained")
				}
				if tc.query == "run" {
					again, err := m.units(context.Background(), c)
					if err != nil || !reflect.DeepEqual(again, units) {
						t.Fatal("repeated hot key", err)
					}
				}
				m.e.end(nil)
			})
		}
	}
}

func TestHotMatcherPhraseAndSchemaGate(t *testing.T) {
	m, files, _ := hotMatcherFixture(t, -1)
	leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{{Key: "walk", Surfaces: []string{"walk"}, Docs: []format.DocPosting{
		{DocDelta: 8, WordCount: 8, Runs: []format.Run{{Weight: 24, Positions: []uint32{2}}}},
		{DocDelta: 4294967287, WordCount: 8, Runs: []format.Run{{Weight: 24, Positions: []uint32{2}}}},
	}}}}
	d := boundaryEncode(t, files, leaf)
	r, err := format.DecodeRecord(m.lang.Postings, files[m.lang.Postings.Path()])
	if err != nil {
		t.Fatal(err)
	}
	dir := r.(*format.Directory)
	dir.Entries = append(dir.Entries, boundaryEntry(d, "walk", "walk"))
	m.lang.Postings = boundaryEncode(t, files, dir)
	units, err := m.units(context.Background(), parseQuery(`"run walk"`, "en")[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 2 {
		t.Fatal("missing phrase units")
	}
	for i, u := range units {
		if len(u) != 2 {
			t.Fatal("phrase document loss")
		}
		for _, id := range []uint32{8, 4294967295} {
			x, ok := u[id].lookup(uint32(i + 1))
			if len(u[id]) != 1 || !ok || x.value != 24 {
				t.Fatalf("phrase unit%d doc%d: %v", i, id, u[id])
			}
		}
	}
	m.e.end(nil)
	// Current public schemas must fail closed on a wrapper tree.
	m, _, _ = hotMatcherFixture(t, -1)
	m.e.manifest.Schema = format.ColumnManifestSchema
	units, err = m.units(context.Background(), parseQuery("run", "en")[0])
	if err == nil || units != nil {
		t.Fatal("old schema admitted wrapper")
	}
	m.e.end(err)
}

func TestHotMatcherWrongDF(t *testing.T) {
	for _, q := range []string{"run", "ru*", "runn*"} {
		m, files, _ := hotMatcherFixture(t, 0)
		r, err := format.DecodeRecord(m.lang.Postings, files[m.lang.Postings.Path()])
		if err != nil {
			t.Fatal(err)
		}
		dir := r.(*format.Directory)
		r, err = format.DecodeRecord(dir.Entries[0].Descriptor(), files[dir.Entries[0].Descriptor().Path()])
		if err != nil {
			t.Fatal(err)
		}
		root := r.(*format.PostingsRoot)
		root.DF = 1
		d := boundaryEncode(t, files, root)
		dir.Entries[0] = boundaryEntry(d, "run", "run")
		m.lang.Postings = boundaryEncode(t, files, dir)
		units, err := m.units(context.Background(), parseQuery(q, "en")[0])
		boundaryError(t, err, CodeInconsistent, root.Blocks.Descriptor().Path())
		if units != nil {
			t.Fatal("wrong DF returned units")
		}
		boundaryRollback(t, m.e, err)
	}
}

func TestHotMatcherLateCorruption(t *testing.T) {
	for _, q := range []string{"run", "ru*", "runn*"} {
		m, files, last := hotMatcherFixture(t, 0)
		b := append([]byte(nil), files[last.Path()]...)
		b[len(b)-1] ^= 1
		files[last.Path()] = b
		units, err := m.units(context.Background(), parseQuery(q, "en")[0])
		boundaryError(t, err, format.CodeDigest, last.Path())
		if units != nil {
			t.Fatal("partial units escaped")
		}
		boundaryRollback(t, m.e, err)
	}
}

func TestHotMatcherWaitingBlockLifecycle(t *testing.T) {
	for _, mode := range []string{"token", "cancel", "replace"} {
		m, files, _ := hotMatcherFixture(t, 0)
		c := newMatcherCursor(m, parseQuery("run", "en")[0])
		// Supply lexical root and wrapper, leaving block-directory need outstanding.
		for i := 0; i < 2; i++ {
			s, err := c.next(context.Background())
			if err != nil || s.Need == nil {
				t.Fatal("missing lexical need", err)
			}
			if err := c.supply(context.Background(), *s.Need, files[s.Need.Desc.Path()], nil); err != nil {
				t.Fatal(err)
			}
		}
		s, err := c.next(context.Background())
		if err != nil || s.Need == nil || c.blocks == nil {
			t.Fatal("missing block need", err)
		}
		n := *s.Need
		ctx := context.Background()
		code := CodeInconsistent
		switch mode {
		case "token":
			n.Token++
		case "cancel":
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
			code = CodeFetch
		case "replace":
			m.e.begin()
		}
		err = c.supply(ctx, n, files[n.Desc.Path()], nil)
		if err == nil {
			t.Fatal("bad block supply accepted")
		}
		if code == CodeFetch {
			boundaryError(t, err, code, n.Desc.Path())
		} else if CodeOf(err) != code {
			t.Fatal(err)
		}
		if c.blocks != nil || c.route != nil || c.prefix != nil || c.need != nil || c.all != nil || !c.done {
			t.Fatal("failure retained state")
		}
		if _, again := c.next(context.Background()); again != err {
			t.Fatal("terminal error changed")
		}
		m.e.end(err)
	}
}

func BenchmarkHotMatcherExact(b *testing.B) {
	// Fixture transport excluded; complete engine/request/matcher work included.
	// Test helper requires *testing.T, so use the block fixture's common corpus
	// through an independently assembled directory here.
	files, root := blockCursorFixture(b)
	root.Key = "hot"
	stored, d, err := format.Encode(root)
	if err != nil {
		b.Fatal(err)
	}
	files[d.Path()] = stored
	stored, outer, err := format.Encode(&format.Directory{Entries: []format.DirEntry{boundaryEntry(d, "hot", "hot")}})
	if err != nil {
		b.Fatal(err)
	}
	files[outer.Path()] = stored
	lang := format.LanguageRoot{Profile: "en", Documents: 3, TotalWords: 12, Postings: outer}
	cl := clause{words: []analysis.QueryWord{{Terms: []analysis.Term{{Key: "hot"}}}}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e := blockCursorEngine(files, -1)
		e.manifest.Analyser = "a"
		e.manifest.Schema = "tsuri-manifest-v3"
		m := &matcher{e: e, lang: lang, words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
		if _, err := m.units(context.Background(), cl); err != nil {
			b.Fatal(err)
		}
		e.end(nil)
	}
}

func TestHotMatcherStagedProgress(t *testing.T) {
	m, files, _ := hotMatcherFixture(t, -1)
	c := newMatcherCursor(m, parseQuery("run", "en")[0])
	var previous uint64
	seen := map[string]bool{}
	for steps := 0; steps < 20; steps++ {
		s, err := c.next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if s.Done {
			if len(s.Units) != 1 || len(s.Units[0]) != 2 {
				t.Fatal("missing units")
			}
			break
		}
		if s.Need == nil {
			t.Fatal("missing need")
		}
		n := *s.Need
		again, err := c.next(context.Background())
		if err != nil || again.Need == nil || *again.Need != n || seen[n.Desc.Path()] || n.Token <= previous {
			t.Fatal("need replay")
		}
		seen[n.Desc.Path()] = true
		previous = n.Token
		if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
			t.Fatal(err)
		}
	}
	if !c.done || len(seen) != 5 || len(m.e.fetcher.(*MapFetcher).Requests) != 0 {
		t.Fatal("staged completion/host ownership")
	}
	m.e.end(nil)
}
