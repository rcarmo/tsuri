// Package search queries a Tsuri index generation through a Fetcher.
package search

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// Fetcher returns the bytes of a file relative to the index root. It must
// not return, or read, more than one byte beyond limit; a larger file fails
// with format code size_limit.
type Fetcher interface {
	Fetch(ctx context.Context, path string, limit int64) ([]byte, error)
}

// ReadLimited reads r up to limit bytes and fails with size_limit when r
// holds more.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, &format.Error{Code: format.CodeSize, Msg: fmt.Sprintf("more than %d bytes", limit)}
	}
	return b, nil
}

// DirFetcher reads files under a local directory.
type DirFetcher string

// Fetch implements Fetcher.
func (d DirFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	if !fs.ValidPath(p) {
		return nil, fmt.Errorf("invalid path %q", p)
	}
	f, err := os.Open(filepath.Join(string(d), filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadLimited(f, limit)
}

// MapFetcher serves files from memory and records each request.
type MapFetcher struct {
	Files    map[string][]byte
	Requests []string
}

// Fetch implements Fetcher.
func (m *MapFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	m.Requests = append(m.Requests, p)
	b, ok := m.Files[path.Clean(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	if int64(len(b)) > limit {
		return nil, &format.Error{Code: format.CodeSize, Msg: fmt.Sprintf("%d bytes, limit %d", len(b), limit)}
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
	var se *Error
	if errors.As(err, &se) {
		return err
	}
	code := format.CodeOf(err)
	if errors.Is(err, errInconsistent) {
		code = CodeInconsistent
	} else if code == "" {
		code = CodeFetch
	}
	return &Error{Path: p, Code: code, Err: err}
}

func inconsistent(p, msg string, args ...any) error {
	return &Error{Path: p, Code: CodeInconsistent, Err: fmt.Errorf(msg, args...)}
}

type cached struct {
	desc format.Descriptor
	rec  format.Record
}

// Engine reads one generation. It is not safe for concurrent use.
type Engine struct {
	fetcher  Fetcher
	head     format.Head
	manifest *format.Manifest
	cache    map[string]cached
	// pending holds objects first loaded by the current request.
	pending map[string]cached
}

// Open reads and verifies head.json and its manifest.
func Open(ctx context.Context, f Fetcher) (*Engine, error) {
	hb, err := f.Fetch(ctx, "head.json", format.MaxHeadSize)
	if err != nil {
		return nil, wrap("head.json", err)
	}
	head, err := format.DecodeHead(hb)
	if err != nil {
		return nil, wrap("head.json", err)
	}
	e, err := OpenManifest(ctx, f, head.Manifest)
	if err != nil {
		return nil, err
	}
	e.head = head
	return e, nil
}

// OpenManifest reads and verifies the manifest ref names, without a head.
func OpenManifest(ctx context.Context, f Fetcher, ref format.FileRef) (*Engine, error) {
	head := format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref}
	mb, err := f.Fetch(ctx, head.Manifest.Path, format.MaxManifestSize)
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
	return &Engine{fetcher: f, head: head, manifest: m, cache: map[string]cached{}}, nil
}

// Manifest returns the verified manifest.
func (e *Engine) Manifest() *format.Manifest { return e.manifest }

// Cached reports whether an object with digest has been accepted.
func (e *Engine) Cached(digest string) bool { _, ok := e.cache[digest]; return ok }

// begin starts a request; end commits its objects only when err is nil.
func (e *Engine) begin() { e.pending = map[string]cached{} }

func (e *Engine) end(err error) {
	if err == nil {
		for k, v := range e.pending {
			e.cache[k] = v
		}
	}
	e.pending = nil
}

// load fetches and decodes d, or reuses an object with the same full
// descriptor, and then applies check in the referencing context.
func (e *Engine) load(ctx context.Context, d format.Descriptor, check func(format.Record) error) (format.Record, error) {
	p := d.Path()
	c, ok := e.cache[d.Digest]
	if !ok {
		c, ok = e.pending[d.Digest]
	}
	if ok && c.desc != d {
		return nil, &Error{Path: p, Code: format.CodeDescriptor, Err: fmt.Errorf("reference kind %d size %d/%d conflicts with loaded kind %d size %d/%d",
			d.Kind, d.StoredSize, d.DecodedSize, c.desc.Kind, c.desc.StoredSize, c.desc.DecodedSize)}
	}
	if !ok {
		b, err := e.fetcher.Fetch(ctx, p, int64(d.StoredSize))
		if err != nil {
			return nil, wrap(p, err)
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return nil, wrap(p, err)
		}
		c = cached{desc: d, rec: r}
	}
	if check != nil {
		if err := check(c.rec); err != nil {
			return nil, wrap(p, err)
		}
	}
	if e.pending != nil {
		if _, done := e.cache[d.Digest]; !done {
			e.pending[d.Digest] = c
		}
	}
	return c.rec, nil
}

// tree describes the context of a directory tree.
type tree struct {
	leaf    format.Kind
	profile string // postings trees only
}

func (t tree) docs() bool { return t.leaf == format.KindDocValues }

func isDocKey(s string) bool {
	if len(s) != 10 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// checkDir checks a directory against its role and its parent entry's
// range (nil for a root).
func (e *Engine) checkDir(t tree, parent *format.DirEntry) func(format.Record) error {
	return func(r format.Record) error {
		dir, ok := r.(*format.Directory)
		if !ok {
			return fmt.Errorf("%w: expected a directory", errInconsistent)
		}
		for i, en := range dir.Entries {
			if en.Kind != format.KindDirectory && en.Kind != t.leaf {
				return fmt.Errorf("%w: entry %d of kind %d in a tree of kind %d", errInconsistent, i, en.Kind, t.leaf)
			}
			if t.docs() && (!isDocKey(en.Low) || !isDocKey(en.High)) {
				return fmt.Errorf("%w: entry %d range %q..%q is not ten-digit document IDs", errInconsistent, i, en.Low, en.High)
			}
		}
		if parent != nil && (dir.Entries[0].Low != parent.Low || dir.Entries[len(dir.Entries)-1].High != parent.High) {
			return fmt.Errorf("%w: directory spans %q..%q, parent entry %q..%q", errInconsistent, dir.Entries[0].Low, dir.Entries[len(dir.Entries)-1].High, parent.Low, parent.High)
		}
		return nil
	}
}

// checkLeaf checks a leaf against its tree and entry range.
func (e *Engine) checkLeaf(t tree, en format.DirEntry) func(format.Record) error {
	return func(r format.Record) error {
		var first, last string
		switch leaf := r.(type) {
		case *format.PostingsLeaf:
			if t.leaf != format.KindPostings {
				return fmt.Errorf("%w: postings leaf in a document tree", errInconsistent)
			}
			if err := leaf.RequireAnalyser(e.manifest.Analyser, t.profile); err != nil {
				return err
			}
			first, last = leaf.Terms[0].Key, leaf.Terms[len(leaf.Terms)-1].Key
		case *format.DocValues:
			if t.leaf != format.KindDocValues {
				return fmt.Errorf("%w: document values in a postings tree", errInconsistent)
			}
			first, last = index.DocKey(leaf.Docs[0].DocID), index.DocKey(leaf.Docs[len(leaf.Docs)-1].DocID)
		default:
			return fmt.Errorf("%w: unexpected leaf record", errInconsistent)
		}
		if first != en.Low || last != en.High {
			return fmt.Errorf("%w: leaf spans %q..%q, entry %q..%q", errInconsistent, first, last, en.Low, en.High)
		}
		return nil
	}
}

var errInconsistent = errors.New("context check")

// route descends from root to the leaf whose range contains key. It
// returns nil when no range contains the key.
func (e *Engine) route(ctx context.Context, root format.Descriptor, key string, t tree) (format.Record, format.Descriptor, error) {
	d := root
	var parent *format.DirEntry
	for depth := 0; ; depth++ {
		if depth > 16 {
			return nil, d, inconsistent(d.Path(), "directory deeper than 16 levels")
		}
		r, err := e.load(ctx, d, e.checkDir(t, parent))
		if err != nil {
			return nil, d, err
		}
		dir := r.(*format.Directory)
		i := sort.Search(len(dir.Entries), func(i int) bool { return dir.Entries[i].High >= key })
		if i == len(dir.Entries) || dir.Entries[i].Low > key {
			return nil, d, nil
		}
		entry := dir.Entries[i]
		if entry.Kind == format.KindDirectory {
			d, parent = entry.Descriptor(), &entry
			continue
		}
		leaf, err := e.load(ctx, entry.Descriptor(), e.checkLeaf(t, entry))
		return leaf, entry.Descriptor(), err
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

func (e *Engine) Search(ctx context.Context, query, profile string) (results []Result, err error) {
	e.begin()
	defer func() {
		if err != nil {
			results = nil
		}
		e.end(err)
	}()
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
	r, _, err := e.route(ctx, lang.Postings, key, tree{leaf: format.KindPostings, profile: lang.Profile})
	if err != nil || r == nil {
		return nil, err
	}
	leaf := r.(*format.PostingsLeaf)
	i := sort.Search(len(leaf.Terms), func(i int) bool { return leaf.Terms[i].Key >= key })
	if i == len(leaf.Terms) || leaf.Terms[i].Key != key {
		return nil, nil
	}
	return &leaf.Terms[i], nil
}

func (e *Engine) docValue(ctx context.Context, id uint32) (format.DocValue, error) {
	r, d, err := e.route(ctx, e.manifest.Documents, index.DocKey(id), tree{leaf: format.KindDocValues})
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
	return format.DocValue{}, inconsistent(d.Path(), "no document values for document %d", id)
}

// Fragment loads a result's fragment.
func (e *Engine) Fragment(ctx context.Context, r Result) (f *format.Fragment, err error) {
	e.begin()
	defer func() {
		if err != nil {
			f = nil
		}
		e.end(err)
	}()
	rec, err := e.load(ctx, r.fragment, func(rec format.Record) error {
		f, ok := rec.(*format.Fragment)
		if !ok {
			return fmt.Errorf("%w: expected a fragment", errInconsistent)
		}
		if f.DocID != r.DocID || f.URL != r.URL {
			return fmt.Errorf("%w: fragment of document %d at %q, want %d at %q", errInconsistent, f.DocID, f.URL, r.DocID, r.URL)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rec.(*format.Fragment), nil
}

// Verify loads the whole generation with the in-context checks and also
// checks statistics and agreement between postings and document values.
// It returns every reachable path.
func Verify(ctx context.Context, f Fetcher) (paths []string, err error) {
	e, err := Open(ctx, f)
	if err != nil {
		return nil, err
	}
	return e.verify(ctx)
}

// VerifyManifest is Verify for a manifest that no head names yet. The
// returned paths exclude head.json.
func VerifyManifest(ctx context.Context, f Fetcher, ref format.FileRef) ([]string, error) {
	e, err := OpenManifest(ctx, f, ref)
	if err != nil {
		return nil, err
	}
	paths, err := e.verify(ctx)
	if err != nil {
		return nil, err
	}
	out := paths[:0]
	for _, p := range paths {
		if p != "head.json" {
			out = append(out, p)
		}
	}
	return out, nil
}

func (e *Engine) verify(ctx context.Context) (paths []string, err error) {
	e.begin()
	defer func() { e.end(err) }()
	paths = []string{"head.json", e.head.Manifest.Path}
	values := map[uint32]format.DocValue{}
	postingWords := map[string]map[uint32]uint32{}
	var walk func(d format.Descriptor, t tree, parent *format.DirEntry) error
	walk = func(d format.Descriptor, t tree, parent *format.DirEntry) error {
		r, err := e.load(ctx, d, e.checkDir(t, parent))
		if err != nil {
			return err
		}
		paths = append(paths, d.Path())
		for _, en := range r.(*format.Directory).Entries {
			if en.Kind == format.KindDirectory {
				en := en
				if err := walk(en.Descriptor(), t, &en); err != nil {
					return err
				}
				continue
			}
			leaf, err := e.load(ctx, en.Descriptor(), e.checkLeaf(t, en))
			if err != nil {
				return err
			}
			paths = append(paths, en.Descriptor().Path())
			switch leaf := leaf.(type) {
			case *format.PostingsLeaf:
				words := postingWords[t.profile]
				for _, term := range leaf.Terms {
					var id uint32
					for _, p := range term.Docs {
						id += p.DocDelta
						if w, ok := words[id]; ok && w != p.WordCount {
							return inconsistent(en.Descriptor().Path(), "document %d has word counts %d and %d", id, w, p.WordCount)
						}
						words[id] = p.WordCount
					}
				}
			case *format.DocValues:
				for _, v := range leaf.Docs {
					if _, dup := values[v.DocID]; dup {
						return inconsistent(en.Descriptor().Path(), "document %d listed twice", v.DocID)
					}
					values[v.DocID] = v
				}
			}
		}
		return nil
	}
	if err := walk(e.manifest.Documents, tree{leaf: format.KindDocValues}, nil); err != nil {
		return nil, err
	}
	for _, l := range e.manifest.Languages {
		postingWords[l.Profile] = map[uint32]uint32{}
		if err := walk(l.Postings, tree{leaf: format.KindPostings, profile: l.Profile}, nil); err != nil {
			return nil, err
		}
		var docs uint32
		var words uint64
		for _, v := range values {
			if v.Language == l.Profile {
				docs++
				words += uint64(v.WordCount)
			}
		}
		if docs != l.Documents || words != l.TotalWords {
			return nil, inconsistent(e.head.Manifest.Path, "profile %s declares %d documents and %d words, document values hold %d and %d", l.Profile, l.Documents, l.TotalWords, docs, words)
		}
		for id, w := range postingWords[l.Profile] {
			v, ok := values[id]
			if !ok || v.Language != l.Profile || v.WordCount != w {
				return nil, inconsistent(l.Postings.Path(), "postings document %d (%d words) disagrees with its document values", id, w)
			}
		}
	}
	ids := make([]uint32, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		v := values[id]
		r := Result{DocID: id, URL: v.URL, fragment: format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize}}
		if _, err := e.load(ctx, r.fragment, func(rec format.Record) error {
			f, ok := rec.(*format.Fragment)
			if !ok || f.DocID != id || f.URL != v.URL {
				return fmt.Errorf("%w: fragment does not match document %d", errInconsistent, id)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		paths = append(paths, r.fragment.Path())
	}
	sort.Strings(paths)
	return paths, nil
}
