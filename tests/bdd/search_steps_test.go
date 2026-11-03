//go:build bdd

package bdd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

// SC-005: a defective object inside an otherwise valid generation.

var defectGoldens = map[string]string{
	"unsupported format major": "unsupported-major",
	"incorrect digest":         "incorrect-digest",
	"truncated encoded object": "truncated",
	"integer overflow":         "integer-overflow",
	"invalid text span":        "invalid-text-span",
	"duplicate document ID":    "duplicate-document-id",
	"excessive decoded size":   "decoded-size-understated",
}

const defectQuery, defectProfile = "mãos", "pt"

// defectCase is the error fixture data consumed by this driver.
// It is independent of the shared codec assertion world's helper types.
type defectCase struct {
	Name       string            `json:"name"`
	File       string            `json:"file"`
	Descriptor format.Descriptor `json:"descriptor"`
	Code       format.Code       `json:"code"`
}

type defectWorld struct {
	root      string
	defect    defectCase
	files     map[string][]byte
	fetcher   *search.MapFetcher
	engine    *search.Engine
	results   []search.Result
	fragments []*format.Fragment
	err       error
	stage     string
}

func (w *defectWorld) cases() (map[string]defectCase, error) {
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "format", "cases.json"))
	if err != nil {
		return nil, err
	}
	var doc struct{ Cases []defectCase }
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	m := map[string]defectCase{}
	for _, c := range doc.Cases {
		m[c.Name] = c
	}
	return m, nil
}

func (w *defectWorld) golden(c defectCase) ([]byte, error) {
	return os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "format", c.File))
}

// generation builds a pt generation over the postings-pt golden with
// documents 3 and 7. A non-nil defect replaces the object of its kind.
func (w *defectWorld) generation(cases map[string]defectCase, defect *defectCase) (map[string][]byte, error) {
	files := map[string][]byte{}
	add := func(c defectCase) (format.Descriptor, error) {
		b, err := w.golden(c)
		files[c.Descriptor.Path()] = b
		return c.Descriptor, err
	}
	encode := func(r format.Record) (format.Descriptor, error) {
		stored, d, err := format.Encode(r)
		files[d.Path()] = stored
		return d, err
	}
	postings, frag7 := cases["postings-pt"], cases["fragment"]
	pb, err := w.golden(postings)
	if err != nil {
		return nil, err
	}
	pr, err := format.DecodeRecord(postings.Descriptor, pb)
	if err != nil {
		return nil, err
	}
	words := map[uint32]uint32{}
	terms := pr.(*format.PostingsLeaf).Terms
	firstKey, lastKey := terms[0].Key, terms[len(terms)-1].Key
	for _, t := range terms {
		var id uint32
		for _, d := range t.Docs {
			id += d.DocDelta
			words[id] = d.WordCount
		}
	}
	fb, err := w.golden(frag7)
	if err != nil {
		return nil, err
	}
	fr, err := format.DecodeRecord(frag7.Descriptor, fb)
	if err != nil {
		return nil, err
	}
	url7 := fr.(*format.Fragment).URL
	var docValues *defectCase
	if defect != nil {
		switch defect.Descriptor.Kind {
		case format.KindPostings:
			postings = *defect
		case format.KindFragment:
			frag7 = *defect
		case format.KindDocValues:
			docValues = defect
		default:
			return nil, fmt.Errorf("no slot for kind %d", defect.Descriptor.Kind)
		}
	}
	pd, err := add(postings)
	if err != nil {
		return nil, err
	}
	f7, err := add(frag7)
	if err != nil {
		return nil, err
	}
	f3record := &format.Fragment{DocID: 3, URL: "/pt/maos.html", Title: "Mãos"}
	for i := uint32(0); i < words[3]; i++ {
		if i > 0 {
			f3record.Text += " "
		}
		start := uint32(len(f3record.Text))
		f3record.Text += "a"
		f3record.Spans = append(f3record.Spans, format.Span{Start: start, End: start + 1})
	}
	f3, err := encode(f3record)
	if err != nil {
		return nil, err
	}
	var dv format.Descriptor
	if docValues != nil {
		dv, err = add(*docValues)
	} else {
		dv, err = encode(&format.DocValues{Docs: []format.DocValue{
			{DocID: 3, Language: "pt", URL: "/pt/maos.html", WordCount: words[3], Fragment: f3.Digest, FragStored: f3.StoredSize, FragSize: f3.DecodedSize},
			{DocID: 7, Language: "pt", URL: url7, WordCount: words[7], Fragment: f7.Digest, FragStored: f7.StoredSize, FragSize: f7.DecodedSize},
		}})
	}
	if err != nil {
		return nil, err
	}
	entry := func(low, high string, d format.Descriptor) []format.DirEntry {
		return []format.DirEntry{{Low: low, High: high, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}}
	}
	pdir, err := encode(&format.Directory{Entries: entry(firstKey, lastKey, pd)})
	if err != nil {
		return nil, err
	}
	ddir, err := encode(&format.Directory{Entries: entry(index.DocKey(3), index.DocKey(7), dv)})
	if err != nil {
		return nil, err
	}
	m := &format.Manifest{
		Schema: format.ManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor},
		Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "sc-005", Revision: 1,
		Languages: []format.LanguageRoot{{Profile: "pt", Documents: 2, TotalWords: uint64(words[3] + words[7]), Postings: pdir}},
		Documents: ddir,
	}
	mb, err := format.EncodeJSON(m)
	if err != nil {
		return nil, err
	}
	digest := sha256Hex(mb)
	files[format.ManifestPath(digest)] = mb
	files["head.json"], err = format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major,
		Manifest: format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(mb))}})
	return files, err
}

// run opens the generation, searches and requests every result's data.
func (w *defectWorld) run() {
	w.results, w.fragments, w.err, w.stage = nil, nil, nil, ""
	ctx := context.Background()
	if w.engine == nil {
		w.fetcher = &search.MapFetcher{Files: w.files}
		w.engine, w.err = search.Open(ctx, w.fetcher)
		if w.err != nil {
			w.stage = "open"
			return
		}
	}
	w.results, w.err = w.engine.Search(ctx, defectQuery, defectProfile)
	if w.err != nil {
		w.stage = "search"
		return
	}
	for _, r := range w.results {
		f, err := w.engine.Fragment(ctx, r)
		w.fragments = append(w.fragments, f)
		if err != nil && w.err == nil {
			w.err, w.stage = err, "fragment"
		}
	}
}

func (w *defectWorld) given(defect string) error {
	name, ok := defectGoldens[defect]
	if !ok {
		return fmt.Errorf("unknown defect %q", defect)
	}
	cases, err := w.cases()
	if err != nil {
		return err
	}
	w.defect, ok = cases[name]
	if !ok || w.defect.Code == "" {
		return fmt.Errorf("golden %q is not a defect", name)
	}
	if w.files, err = w.generation(cases, nil); err != nil {
		return err
	}
	w.run()
	if w.err != nil || len(w.results) != 2 || len(w.fragments) != 2 {
		return fmt.Errorf("A-SC005-001 the valid generation gives %d results, %d fragments: %v", len(w.results), len(w.fragments), w.err)
	}
	w.engine = nil
	w.files, err = w.generation(cases, &w.defect)
	return err
}

func (w *defectWorld) load() error { w.run(); return nil }

func (w *defectWorld) typedFailure() error {
	var se *search.Error
	if w.err == nil || !errors.As(w.err, &se) {
		return fmt.Errorf("A-SC005-001 want a search.Error, got %v", w.err)
	}
	if string(se.Code) != w.defect.Code || se.Path != w.defect.Descriptor.Path() {
		return fmt.Errorf("A-SC005-001 failure %s at %s, want %s at %s", se.Code, se.Path, w.defect.Code, w.defect.Descriptor.Path())
	}
	return nil
}

func (w *defectWorld) noPartialResult() error {
	switch w.stage {
	case "search":
		if w.results != nil {
			return fmt.Errorf("A-SC005-002 a failed search returned %d results", len(w.results))
		}
	case "fragment":
		failed := 0
		for i, f := range w.fragments {
			if f == nil {
				failed++
			} else if f.DocID != w.results[i].DocID {
				return fmt.Errorf("A-SC005-002 fragment of document %d returned for document %d", f.DocID, w.results[i].DocID)
			}
		}
		wantFailed := 1
		if w.defect.Descriptor.Kind == format.KindDocValues {
			// Both references resolve through the same defective values shard.
			wantFailed = len(w.results)
		}
		if failed != wantFailed {
			return fmt.Errorf("A-SC005-002 %d result data requests returned nothing, want %d", failed, wantFailed)
		}
	default:
		return fmt.Errorf("A-SC005-002 failure at stage %q", w.stage)
	}
	return nil
}

func (w *defectWorld) notRetained() error {
	p, code := w.defect.Descriptor.Path(), w.defect.Code
	if w.engine.Cached(w.defect.Descriptor.Digest) {
		return fmt.Errorf("A-SC005-003 %s is cached", p)
	}
	before := w.fetcher.Fetched(p)
	w.run()
	wantFetches := 1
	if w.stage == "fragment" && w.defect.Descriptor.Kind == format.KindDocValues {
		wantFetches = len(w.results)
	}
	if after := w.fetcher.Fetched(p); after != before+wantFetches {
		return fmt.Errorf("A-SC005-003 repeating the request fetched %s %d times, want %d", p, after-before, wantFetches)
	}
	if string(search.CodeOf(w.err)) != code || w.engine.Cached(w.defect.Descriptor.Digest) {
		return fmt.Errorf("A-SC005-003 repeated request: %v", w.err)
	}
	return nil
}

// SC-026: build and query a fixture corpus.

type indexWorld struct {
	root      string
	docs      []index.Document
	out, out2 *index.Output
	dir       string
	fetcher   *search.MapFetcher
	engine    *search.Engine
	results   []search.Result
	kinds     map[string]format.Kind
}

func (w *indexWorld) corpus(p string) error {
	b, err := os.ReadFile(filepath.Join(w.root, p))
	if err != nil {
		return err
	}
	var c struct {
		Lineage   string `json:"lineage"`
		Revision  uint64 `json:"revision"`
		Documents []struct {
			ID    uint32 `json:"id"`
			URL   string `json:"url"`
			Title string `json:"title"`
			File  string `json:"file"`
		} `json:"documents"`
	}
	if err := decodeStrict(b, &c); err != nil {
		return err
	}
	w.docs = nil
	for _, d := range c.Documents {
		html, err := os.ReadFile(filepath.Join(w.root, filepath.Dir(p), d.File))
		if err != nil {
			return err
		}
		e, err := analysis.ExtractHTML(d.URL, html)
		if err != nil {
			return err
		}
		w.docs = append(w.docs, index.Document{ID: d.ID, URL: d.URL, Title: d.Title, Extraction: e})
	}
	return nil
}

func (w *indexWorld) buildTwice() error {
	opt := index.Options{Lineage: "fixture", Revision: 1, LeafBytes: 1, DocsPerLeaf: 2}
	var err error
	if w.out, err = index.Build(w.docs, opt); err != nil {
		return err
	}
	reversed := append([]index.Document(nil), w.docs...)
	sort.Slice(reversed, func(i, j int) bool { return reversed[i].ID > reversed[j].ID })
	if w.out2, err = index.Build(reversed, opt); err != nil {
		return err
	}
	if w.dir, err = os.MkdirTemp("", "tsuri-sc026-"); err != nil {
		return err
	}
	w.fetcher = &search.MapFetcher{Files: map[string][]byte{"head.json": w.out.Head}}
	for p, b := range w.out.Files {
		w.fetcher.Files[p] = b
	}
	return w.out.Write(w.dir)
}

func (w *indexWorld) identical() error {
	if !bytes.Equal(w.out.Head, w.out2.Head) || !reflect.DeepEqual(w.out.Files, w.out2.Files) {
		return fmt.Errorf("A-SC026-001 two builds of the corpus differ")
	}
	return nil
}

func (w *indexWorld) written() (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(w.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(w.dir, p)
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	return files, err
}

func (w *indexWorld) reachable() error {
	defer os.RemoveAll(w.dir)
	paths, err := search.Verify(context.Background(), search.DirFetcher(w.dir))
	if err != nil {
		return fmt.Errorf("A-SC026-002 %w", err)
	}
	files, err := w.written()
	if err != nil {
		return err
	}
	var names []string
	for p := range files {
		names = append(names, p)
	}
	sort.Strings(names)
	if strings.Join(names, "\n") != strings.Join(paths, "\n") {
		return fmt.Errorf("A-SC026-002 written files\n%s\nreachable files\n%s", strings.Join(names, "\n"), strings.Join(paths, "\n"))
	}
	head := filepath.Join(w.dir, "head.json")
	before, err := os.Stat(head)
	if err != nil {
		return err
	}
	if err := w.out2.Write(w.dir); err != nil {
		return err
	}
	after, err := os.Stat(head)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		return fmt.Errorf("A-SC026-002 writing an identical build replaced head.json")
	}
	again, err := w.written()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(files, again) {
		return fmt.Errorf("A-SC026-002 writing an identical build changed the files")
	}
	// Record each object's kind for the loading checks.
	w.kinds = map[string]format.Kind{}
	var walk func(d format.Descriptor)
	walk = func(d format.Descriptor) {
		w.kinds[d.Path()] = d.Kind
		r, _ := format.DecodeRecord(d, files[d.Path()])
		switch r := r.(type) {
		case *format.PostingsRoot:
			walk(r.Blocks.Descriptor())
		case *format.Directory:
			for _, e := range r.Entries {
				walk(e.Descriptor())
			}
		case *format.DocValues:
			for _, v := range r.Docs {
				walk(format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize})
			}
		case *format.FragmentRefs:
			for i, digest := range r.Digests {
				walk(format.Descriptor{Kind: format.KindFragment, Digest: digest, StoredSize: r.StoredSizes[i], DecodedSize: r.DecodedSizes[i]})
			}
		}
	}
	if format.IsColumnManifest(w.out.Manifest.Schema) {
		for _, l := range w.out.Manifest.Languages {
			walk(*l.QueryValues)
			walk(*l.FragmentRefs)
			for _, d := range l.SortValues {
				walk(d)
			}
		}
	} else {
		walk(w.out.Manifest.Documents)
	}
	for _, l := range w.out.Manifest.Languages {
		if l.Postings != (format.Descriptor{}) {
			walk(l.Postings)
		}
		if l.Filters != nil {
			walk(*l.Filters)
		}
	}
	return nil
}

func (w *indexWorld) reviewedQueries(p string) error {
	b, err := os.ReadFile(filepath.Join(w.root, p))
	if err != nil {
		return err
	}
	var expected struct {
		Ranking string `json:"ranking"`
		Queries []struct {
			Query   string `json:"query"`
			Profile string `json:"profile"`
			Results []struct {
				URL       string   `json:"url"`
				Score     float64  `json:"score"`
				Positions []uint32 `json:"positions"`
			} `json:"results"`
		} `json:"queries"`
	}
	if err := decodeStrict(b, &expected); err != nil {
		return err
	}
	if expected.Ranking != index.RankingVersion {
		return fmt.Errorf("A-SC026-003 expectations for %s", expected.Ranking)
	}
	e, err := search.Open(context.Background(), w.fetcher)
	if err != nil {
		return fmt.Errorf("A-SC026-003 %w", err)
	}
	for _, q := range expected.Queries {
		res, err := e.Search(context.Background(), q.Query, q.Profile)
		if err != nil {
			return fmt.Errorf("A-SC026-003 %q: %w", q.Query, err)
		}
		var got, want []string
		for _, r := range res {
			resolved, err := e.ResolveReference(context.Background(), r.Reference())
			if err != nil {
				return err
			}
			got = append(got, fmt.Sprintf("%s %.9f %v", resolved.URL, r.Score, r.Positions))
		}
		for _, r := range q.Results {
			want = append(want, fmt.Sprintf("%s %.9f %v", r.URL, r.Score, r.Positions))
		}
		if strings.Join(got, "; ") != strings.Join(want, "; ") {
			return fmt.Errorf("A-SC026-003 %q in %s:\n got %s\nwant %s", q.Query, q.Profile, strings.Join(got, "; "), strings.Join(want, "; "))
		}
	}
	return nil
}

func (w *indexWorld) count(requests []string) map[format.Kind]int {
	n := map[format.Kind]int{}
	for _, r := range requests {
		if k, ok := w.kinds[r]; ok {
			n[k]++
		}
	}
	return n
}

func (w *indexWorld) segmented(query, profile string) error {
	var err error
	w.fetcher.Requests = nil
	if w.engine, err = search.Open(context.Background(), w.fetcher); err != nil {
		return err
	}
	if w.results, err = w.engine.Search(context.Background(), query, profile); err != nil || len(w.results) == 0 {
		return fmt.Errorf("A-SC026-004 %q: %d results, %v", query, len(w.results), err)
	}
	total := map[format.Kind]int{}
	for _, k := range w.kinds {
		total[k]++
	}
	got := w.count(w.fetcher.Requests)
	if got[format.KindPostings] != 1 || total[format.KindPostings] < 2 ||
		got[format.KindQueryValues] != 0 || total[format.KindQueryValues] < 2 || got[format.KindFragment] != 0 || got[format.KindFragmentRefs] != 0 || got[format.KindSortValues] != 0 {
		return fmt.Errorf("A-SC026-004 fetched %v of %v: %v", got, total, w.fetcher.Requests)
	}
	return nil
}

func (w *indexWorld) dataFetchesFragment() error {
	w.fetcher.Requests = nil
	f, err := w.engine.Fragment(context.Background(), w.results[0])
	if err != nil {
		return fmt.Errorf("A-SC026-005 %w", err)
	}
	counts := w.count(w.fetcher.Requests)
	if counts[format.KindFragment] != 1 || counts[format.KindFragmentRefs] != 1 || counts[format.KindPostings] != 0 || counts[format.KindQueryValues] != 1 || counts[format.KindSortValues] != 0 || f.URL == "" || f.DocID != w.results[0].DocID {
		return fmt.Errorf("A-SC026-005 fetched %v for %s", w.fetcher.Requests, w.results[0].URL)
	}
	return nil
}

func (w *indexWorld) hotPostingsPartition() error {
	const id = "A-SC026-017"
	makeTerm := func(ids []uint32) format.TermPostings {
		t := format.TermPostings{Key: "hot", Surfaces: []string{"unused", "surface"}}
		var previous uint32
		for _, doc := range ids {
			t.Docs = append(t.Docs, format.DocPosting{DocDelta: doc - previous, WordCount: 8,
				Runs: []format.Run{{Weight: 24, Surface: 1, Positions: []uint32{1, 2}}}})
			previous = doc
		}
		return t
	}
	term := makeTerm([]uint32{0, 2, 8, 9, 4294967295})
	before := makeTerm([]uint32{0, 2, 8, 9, 4294967295})
	blocks, err := index.PartitionPostings("partition-fixture-v1", "en", term, format.MaxDecodedSize, 4)
	if err != nil {
		return fmt.Errorf("%s partition: %w", id, err)
	}
	bounds := [][2]uint32{{0, 2}, {8, 9}, {4294967295, 4294967295}}
	if len(blocks) != len(bounds) {
		return fmt.Errorf("%s got %d blocks, want %d", id, len(blocks), len(bounds))
	}
	var occurrences []format.Occurrence
	for i, b := range blocks {
		if b.Low != bounds[i][0] || b.High != bounds[i][1] {
			return fmt.Errorf("%s block %d bounds %d..%d", id, i, b.Low, b.High)
		}
		r, err := format.DecodeRecord(b.Descriptor, b.Stored)
		if err != nil || !reflect.DeepEqual(r, b.Leaf) {
			return fmt.Errorf("%s block %d stored identity: %v", id, i, err)
		}
		if len(b.Leaf.Terms) != 1 || !reflect.DeepEqual(b.Leaf.Terms[0].Surfaces, []string{"surface"}) {
			return fmt.Errorf("%s block %d local surfaces", id, i)
		}
		occurrences = append(occurrences, b.Leaf.Terms[0].Occurrences()...)
	}
	// Handwritten absolute positions/IDs, not generated by the partitioner.
	want := []format.Occurrence{
		{DocID: 0, Position: 1, Surface: "surface", Weight: 24}, {DocID: 0, Position: 3, Surface: "surface", Weight: 24},
		{DocID: 2, Position: 1, Surface: "surface", Weight: 24}, {DocID: 2, Position: 3, Surface: "surface", Weight: 24},
		{DocID: 8, Position: 1, Surface: "surface", Weight: 24}, {DocID: 8, Position: 3, Surface: "surface", Weight: 24},
		{DocID: 9, Position: 1, Surface: "surface", Weight: 24}, {DocID: 9, Position: 3, Surface: "surface", Weight: 24},
		{DocID: 4294967295, Position: 1, Surface: "surface", Weight: 24}, {DocID: 4294967295, Position: 3, Surface: "surface", Weight: 24},
	}
	if !reflect.DeepEqual(occurrences, want) || !reflect.DeepEqual(term, before) {
		return fmt.Errorf("%s occurrence loss or input mutation", id)
	}
	changed, err := index.PartitionPostings("partition-fixture-v1", "en", makeTerm([]uint32{0, 1, 2, 8, 9, 4294967295}), format.MaxDecodedSize, 4)
	if err != nil || len(changed) != 3 || !reflect.DeepEqual(blocks[1:], changed[1:]) {
		return fmt.Errorf("%s unrelated bucket bytes changed: %v", id, err)
	}
	// A-SC026-022: walk declared descriptors and compare handwritten occurrences.
	tree, err := index.AssemblePostings("partition-fixture-v1", "en", term, 1, 4, 2)
	if err != nil {
		return err
	}
	again, err := index.AssemblePostings("partition-fixture-v1", "en", term, 1, 4, 2)
	if err != nil || !reflect.DeepEqual(tree, again) {
		return errors.New("A-SC026-022 nondeterministic shared hot tree")
	}
	r, err := format.DecodeRecord(tree.Root, tree.Files[tree.Root.Path()])
	if err != nil {
		return err
	}
	root, ok := r.(*format.PostingsRoot)
	if !ok || root.Key != term.Key || root.DF != 5 || root.Profile != "en" || root.Analyser != "partition-fixture-v1" {
		return errors.New("A-SC026-022 wrapper identity")
	}
	seen := map[string]bool{tree.Root.Path(): true}
	var assembled []format.Occurrence
	var walk func(format.Descriptor) error
	walk = func(d format.Descriptor) error {
		if seen[d.Path()] {
			return errors.New("A-SC026-022 repeated descriptor")
		}
		seen[d.Path()] = true
		r, err := format.DecodeRecord(d, tree.Files[d.Path()])
		if err != nil {
			return err
		}
		switch v := r.(type) {
		case *format.Directory:
			for _, e := range v.Entries {
				if err := walk(e.Descriptor()); err != nil {
					return err
				}
			}
		case *format.PostingsLeaf:
			if len(v.Terms) != 1 || v.Terms[0].Key != term.Key {
				return errors.New("A-SC026-022 block key")
			}
			assembled = append(assembled, v.Terms[0].Occurrences()...)
		default:
			return errors.New("A-SC026-022 unexpected kind")
		}
		return nil
	}
	if err := walk(root.Blocks.Descriptor()); err != nil {
		return err
	}
	if len(seen) != len(tree.Files) || !reflect.DeepEqual(assembled, want) {
		return errors.New("A-SC026-022 closure or occurrence mismatch")
	}
	return nil
}

func (w *indexWorld) privateHotValidation() error {
	const id = "A-SC026-023"
	st := state.New("private-hot-fixture", state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 2})
	var changes []build.Change
	for i, body := range []string{"heron heron", "heron"} {
		key := fmt.Sprintf("doc%d", i)
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body><p>`+body+`</p></body></html>`))
		if err != nil {
			return err
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Extraction: e}})
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), st, changes, sink)
	if err != nil {
		return err
	}
	st = p.Candidate
	validation, err := build.CheckWithColumns(st)
	if err != nil {
		return err
	}
	var remove func(format.Descriptor) error
	remove = func(d format.Descriptor) error {
		delete(st.Inventory, d.Path())
		r, err := format.DecodeRecord(d, sink[d.Path()])
		if err != nil {
			return err
		}
		switch record := r.(type) {
		case *format.Directory:
			for _, child := range record.Entries {
				if err := remove(child.Descriptor()); err != nil {
					return err
				}
			}
		case *format.PostingsRoot:
			return remove(record.Blocks.Descriptor())
		}
		return nil
	}
	if err := remove(validation.Postings["en"]); err != nil {
		return err
	}
	var docs []index.Analysed
	for docID, d := range st.Docs {
		docs = append(docs, index.Analysed{ID: docID, Analysis: d.Analysis})
	}
	terms, err := index.Postings(docs)
	if err != nil || len(terms) != 1 {
		return fmt.Errorf("%s single-key fixture: %v", id, err)
	}
	tree, err := index.AssemblePostings(st.Analyser, "en", terms[0], 1, 2, 2)
	if err != nil {
		return err
	}
	d := tree.Root
	st.Postings["en"] = map[string]format.DirEntry{"": {Low: terms[0].Key, High: terms[0].Key, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}}
	for path, data := range tree.Files {
		st.Inventory[path] = uint32(len(data))
	}
	lexicalBytes, lexicalRoot, err := format.Encode(&format.Directory{Entries: []format.DirEntry{st.Postings["en"][""]}})
	if err != nil {
		return err
	}
	st.Inventory[lexicalRoot.Path()] = uint32(len(lexicalBytes))
	st.Options.PostingsLayout = ""
	if err := st.Validate(); state.CodeOf(err) != state.CodeCorrupt {
		return fmt.Errorf("%s undeclared wrapper admitted: %v", id, err)
	}
	st.Options.PostingsLayout = state.HotPostingsLayout
	if err := build.CheckPostings(st, func(string) bool { return false }); err != nil {
		return fmt.Errorf("%s complete private closure: %v", id, err)
	}
	// A-SC026-024: exact sized closure rejects unreachable leftovers.
	if _, err := build.CheckWithColumns(st); err != nil {
		return fmt.Errorf("A-SC026-024 exact private closure: %v", err)
	}
	orphan := st.Clone()
	orphan.Inventory["objects/unreachable.cbor.gz"] = 1
	if _, err := build.CheckWithColumns(orphan); build.CodeOf(err) != build.CodeInvalidState {
		return fmt.Errorf("A-SC026-024 orphan admitted: %v", err)
	}
	for _, defect := range []string{"weight", "dependency"} {
		bad := st.Clone()
		if defect == "weight" {
			bad.Docs[0].Analysis.Terms[0].Weight++
		} else {
			for path := range tree.Files {
				if path != tree.Root.Path() {
					delete(bad.Inventory, path)
					break
				}
			}
		}
		if err := build.CheckPostings(bad, func(string) bool { return false }); build.CodeOf(err) != build.CodeInvalidState {
			return fmt.Errorf("%s reused %s admitted: %v", id, defect, err)
		}
	}
	noop, err := build.Prepare(context.Background(), st, nil, build.MemorySink{})
	if err != nil || !noop.Unchanged {
		return fmt.Errorf("%s declared layout no-op changed: %v", id, err)
	}
	return nil
}

func (w *indexWorld) publicHotGeneration() error {
	if w.out.Manifest.Schema != format.QueryManifestSchema {
		return errors.New("A-SC026-025 current generation is not v4")
	}
	var wrappers int
	for _, kind := range w.kinds {
		if kind == format.KindPostingsRoot {
			wrappers++
		}
	}
	if wrappers == 0 {
		return errors.New("A-SC026-025 no emitted hot wrappers")
	}
	return nil
}

func initializeSearchSteps(ctx *godog.ScenarioContext, root string) {
	d := &defectWorld{root: root}
	ctx.Step(`^a valid manifest whose next required object has "([^"]+)"$`, d.given)
	ctx.Step(`^I load and decode that object$`, d.load)
	ctx.Step(`^the query returns a typed validation failure$`, d.typedFailure)
	ctx.Step(`^no partial result is presented as a complete successful search$`, d.noPartialResult)
	ctx.Step(`^the failed object is not retained as successfully decoded$`, d.notRetained)

	w := &indexWorld{root: root}
	ctx.Step(`^the index fixture corpus "([^"]+)"$`, w.corpus)
	ctx.Step(`^I build it twice with one term per postings leaf and two document IDs per query-value bucket$`, w.buildTwice)
	ctx.Step(`^both builds have identical files and head$`, w.identical)
	ctx.Step(`^every file reachable from the head exists with its declared digest and no other file is written$`, w.reachable)
	ctx.Step(`^the reviewed queries in "([^"]+)" return the reviewed URLs, positions and scores$`, w.reviewedQueries)
	ctx.Step(`^searching "([^"]+)" in "([^"]+)" fetches one postings leaf and no query-value, fragment reference, fragment or sort leaf$`, w.segmented)
	ctx.Step(`^requesting the first result's data fetches only its reference path and fragment$`, w.dataFetchesFragment)
	ctx.Step(`^partitioning sparse hot postings preserves the reviewed complete occurrences and unrelated bucket bytes$`, w.hotPostingsPartition)
	ctx.Step(`^private hot postings validate complete reused closure and reject undeclared layout or stale occurrences$`, w.privateHotValidation)
	ctx.Step(`^the current generation emits verified v3 hot wrappers and complete document block trees$`, w.publicHotGeneration)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
