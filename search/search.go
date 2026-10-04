// Package search queries a Tsuri index generation through a Fetcher.
package search

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

// Ranking parameters of tsuri-ranking-v1.
const (
	K1         = 1.2
	B          = 0.75
	BodyWeight = 24
)

// Codes added to the format failure codes.
const (
	CodeFetch               format.Code = "fetch"
	CodeIncompatibleRanking format.Code = "incompatible_ranking"
	CodeInconsistent        format.Code = "inconsistent"
)

// Fetcher returns the bytes of a file relative to the index root.
type Fetcher interface {
	Fetch(ctx context.Context, path string) ([]byte, error)
}

// DirFetcher reads files under a local directory.
type DirFetcher string

// Fetch implements Fetcher.
func (d DirFetcher) Fetch(_ context.Context, p string) ([]byte, error) {
	if !fs.ValidPath(p) {
		return nil, fmt.Errorf("invalid path %q", p)
	}
	return os.ReadFile(filepath.Join(string(d), filepath.FromSlash(p)))
}

// Error is a failed request.
type Error struct {
	Path string
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri search: %s: %s: %v", e.Path, e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a search or format error, or "".
func CodeOf(err error) format.Code {
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return format.CodeOf(err)
}

func wrap(p string, err error) error {
	code := format.CodeOf(err)
	if code == "" {
		code = CodeFetch
	}
	return &Error{Path: p, Code: code, Err: err}
}

func inconsistent(p, msg string, args ...any) error {
	return &Error{Path: p, Code: CodeInconsistent, Err: fmt.Errorf(msg, args...)}
}

// Engine reads one generation. It is not safe for concurrent use.
type Engine struct {
	fetcher  Fetcher
	head     format.Head
	manifest *format.Manifest
	cache    map[string]format.Record
}

// Open reads and verifies head.json and its manifest.
func Open(ctx context.Context, f Fetcher) (*Engine, error) {
	hb, err := f.Fetch(ctx, "head.json")
	if err != nil {
		return nil, wrap("head.json", err)
	}
	head, err := format.DecodeHead(hb)
	if err != nil {
		return nil, wrap("head.json", err)
	}
	mb, err := f.Fetch(ctx, head.Manifest.Path)
	if err != nil {
		return nil, wrap(head.Manifest.Path, err)
	}
	m, err := format.DecodeManifest(head.Manifest, mb)
	if err != nil {
		return nil, wrap(head.Manifest.Path, err)
	}
	if m.Analyser != analysis.AnalyserVersion {
		return nil, &Error{Path: head.Manifest.Path, Code: format.CodeAnalyser, Err: fmt.Errorf("analyser %s, reader %s", m.Analyser, analysis.AnalyserVersion)}
	}
	if m.Ranking != index.RankingVersion {
		return nil, &Error{Path: head.Manifest.Path, Code: CodeIncompatibleRanking, Err: fmt.Errorf("ranking %s, reader %s", m.Ranking, index.RankingVersion)}
	}
	return &Engine{fetcher: f, head: head, manifest: m, cache: map[string]format.Record{}}, nil
}

// Manifest returns the verified manifest.
func (e *Engine) Manifest() *format.Manifest { return e.manifest }

// Cached reports whether the object with digest has been decoded.
func (e *Engine) Cached(digest string) bool { _, ok := e.cache[digest]; return ok }

func (e *Engine) load(ctx context.Context, d format.Descriptor) (format.Record, error) {
	if r, ok := e.cache[d.Digest]; ok {
		return r, nil
	}
	p := d.Path()
	b, err := e.fetcher.Fetch(ctx, p)
	if err != nil {
		return nil, wrap(p, err)
	}
	r, err := format.DecodeRecord(d, b)
	if err != nil {
		return nil, wrap(p, err)
	}
	e.cache[d.Digest] = r
	return r, nil
}

// route descends from root to the leaf of kind want whose range contains
// key. It returns nil when no range contains the key.
func (e *Engine) route(ctx context.Context, root format.Descriptor, key string, want format.Kind) (format.Record, string, error) {
	d := root
	for depth := 0; ; depth++ {
		if depth > 16 {
			return nil, "", inconsistent(d.Path(), "directory deeper than 16 levels")
		}
		r, err := e.load(ctx, d)
		if err != nil {
			return nil, "", err
		}
		dir, ok := r.(*format.Directory)
		if !ok {
			return nil, "", inconsistent(d.Path(), "expected a directory")
		}
		i := sort.Search(len(dir.Entries), func(i int) bool { return dir.Entries[i].High >= key })
		if i == len(dir.Entries) || dir.Entries[i].Low > key {
			return nil, "", nil
		}
		entry := dir.Entries[i]
		switch entry.Kind {
		case format.KindDirectory:
			d = entry.Descriptor()
		case want:
			leaf, err := e.load(ctx, entry.Descriptor())
			return leaf, entry.Descriptor().Path(), err
		default:
			return nil, "", inconsistent(d.Path(), "entry of kind %d in a kind %d directory", entry.Kind, want)
		}
	}
}

// Result is one matching document.
type Result struct {
	DocID     uint32
	URL       string
	Score     float64
	Positions []uint32
	fragment  format.Descriptor
}

// Search runs query under the analysis profile. On error it returns no
// results.
func (e *Engine) Search(ctx context.Context, query, profile string) ([]Result, error) {
	lang, ok := e.manifest.Language(profile)
	if !ok {
		return nil, nil
	}
	words := analysis.AnalyseQuery(query, profile)
	if len(words) == 0 {
		return nil, nil
	}
	terms := map[string]*format.TermPostings{}
	for _, w := range words {
		for _, t := range w.Terms {
			if t.Kind == analysis.KindCompound {
				continue
			}
			if _, done := terms[t.Key]; done {
				continue
			}
			tp, err := e.term(ctx, lang, t.Key)
			if err != nil {
				return nil, err
			}
			terms[t.Key] = tp
		}
	}

	type docScore struct {
		score     float64
		positions map[uint32]bool
		words     int
	}
	docs := map[uint32]*docScore{}
	wordCount := map[uint32]uint32{}
	avg := float64(lang.TotalWords) / float64(lang.Documents)
	for _, w := range words {
		var occ []format.Occurrence
		seenKey := map[string]bool{}
		for _, t := range w.Terms {
			if t.Kind == analysis.KindCompound || seenKey[t.Key] || terms[t.Key] == nil {
				continue
			}
			seenKey[t.Key] = true
			tp := terms[t.Key]
			occ = append(occ, tp.Occurrences()...)
			var id uint32
			for _, d := range tp.Docs {
				id += d.DocDelta
				wordCount[id] = d.WordCount
			}
		}
		tf := map[uint32]float64{}
		pos := map[uint32][]uint32{}
		for _, o := range format.Distinct(occ) {
			tf[o.DocID] += float64(o.Weight) / BodyWeight
			pos[o.DocID] = append(pos[o.DocID], o.Position)
		}
		n := float64(len(tf))
		idf := math.Log(1 + (float64(lang.Documents)-n+0.5)/(n+0.5))
		for id, f := range tf {
			ds := docs[id]
			if ds == nil {
				ds = &docScore{positions: map[uint32]bool{}}
				docs[id] = ds
			}
			norm := K1 * (1 - B + B*float64(wordCount[id])/avg)
			ds.score += idf * f * (K1 + 1) / (f + norm)
			ds.words++
			for _, p := range pos[id] {
				ds.positions[p] = true
			}
		}
	}

	var results []Result
	for id, ds := range docs {
		if ds.words != len(words) {
			continue
		}
		r := Result{DocID: id, Score: ds.score}
		for p := range ds.positions {
			r.Positions = append(r.Positions, p)
		}
		sort.Slice(r.Positions, func(i, j int) bool { return r.Positions[i] < r.Positions[j] })
		results = append(results, r)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].DocID < results[j].DocID })
	for i := range results {
		v, err := e.docValue(ctx, results[i].DocID)
		if err != nil {
			return nil, err
		}
		if v.Language != profile || v.WordCount != wordCount[v.DocID] {
			return nil, inconsistent(e.manifest.Documents.Path(), "document %d values disagree with its postings", v.DocID)
		}
		results[i].URL = v.URL
		results[i].fragment = format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].URL < results[j].URL
	})
	return results, nil
}

func (e *Engine) term(ctx context.Context, lang format.LanguageRoot, key string) (*format.TermPostings, error) {
	r, p, err := e.route(ctx, lang.Postings, key, format.KindPostings)
	if err != nil || r == nil {
		return nil, err
	}
	leaf := r.(*format.PostingsLeaf)
	if err := leaf.RequireAnalyser(e.manifest.Analyser, lang.Profile); err != nil {
		return nil, wrap(p, err)
	}
	i := sort.Search(len(leaf.Terms), func(i int) bool { return leaf.Terms[i].Key >= key })
	if i == len(leaf.Terms) || leaf.Terms[i].Key != key {
		return nil, nil
	}
	return &leaf.Terms[i], nil
}

func (e *Engine) docValue(ctx context.Context, id uint32) (format.DocValue, error) {
	r, p, err := e.route(ctx, e.manifest.Documents, index.DocKey(id), format.KindDocValues)
	if err != nil {
		return format.DocValue{}, err
	}
	if r != nil {
		docs := r.(*format.DocValues).Docs
		i := sort.Search(len(docs), func(i int) bool { return docs[i].DocID >= id })
		if i < len(docs) && docs[i].DocID == id {
			return docs[i], nil
		}
	}
	if p == "" {
		p = e.manifest.Documents.Path()
	}
	return format.DocValue{}, inconsistent(p, "no document values for document %d", id)
}

// Fragment loads a result's fragment.
func (e *Engine) Fragment(ctx context.Context, r Result) (*format.Fragment, error) {
	rec, err := e.load(ctx, r.fragment)
	if err != nil {
		return nil, err
	}
	f := rec.(*format.Fragment)
	if f.DocID != r.DocID || f.URL != r.URL {
		return nil, inconsistent(r.fragment.Path(), "fragment of document %d at %q, want %d at %q", f.DocID, f.URL, r.DocID, r.URL)
	}
	return f, nil
}

// Verify checks that every file reachable from the head exists with its
// declared digest and decodes.
func Verify(ctx context.Context, f Fetcher) (paths []string, err error) {
	e, err := Open(ctx, f)
	if err != nil {
		return nil, err
	}
	paths = []string{"head.json", e.head.Manifest.Path}
	var walk func(d format.Descriptor) error
	walk = func(d format.Descriptor) error {
		r, err := e.load(ctx, d)
		if err != nil {
			return err
		}
		paths = append(paths, d.Path())
		switch r := r.(type) {
		case *format.Directory:
			for _, en := range r.Entries {
				if err := walk(en.Descriptor()); err != nil {
					return err
				}
			}
		case *format.DocValues:
			for _, v := range r.Docs {
				if err := walk(format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(e.manifest.Documents); err != nil {
		return nil, err
	}
	for _, l := range e.manifest.Languages {
		if err := walk(l.Postings); err != nil {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// MapFetcher serves files from memory and records each request.
type MapFetcher struct {
	Files    map[string][]byte
	Requests []string
}

// Fetch implements Fetcher.
func (m *MapFetcher) Fetch(_ context.Context, p string) ([]byte, error) {
	m.Requests = append(m.Requests, p)
	b, ok := m.Files[path.Clean(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	return b, nil
}

// Fetched reports how many times p was requested.
func (m *MapFetcher) Fetched(p string) int {
	n := 0
	for _, r := range m.Requests {
		if r == p {
			n++
		}
	}
	return n
}
