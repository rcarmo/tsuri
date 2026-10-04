// Package search queries a Tsuri index generation through a Fetcher.
package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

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
	desc         format.Descriptor
	rec          format.Record
	bytes        int64
	older, newer *cached
	pending      bool
}

// Engine reads one generation. It is not safe for concurrent use.
type Engine struct {
	fetcher        Fetcher
	head           format.Head
	manifest       *format.Manifest
	cache          map[string]*cached
	cacheBytes     int64
	oldest, newest *cached
	// pending holds objects first loaded by the current request.
	pending map[string]*cached
	// opt and opened control snapshot expiry (TSURI-008.7).
	opt    Options
	opened time.Time
}

// Open reads and verifies head.json and its manifest.
func Open(ctx context.Context, f Fetcher) (*Engine, error) {
	head, err := readHead(ctx, f)
	if err != nil {
		return nil, err
	}
	e, err := OpenManifest(ctx, f, head.Manifest)
	if err != nil {
		return nil, err
	}
	if err := format.CheckHeadClient(head, e.manifest); err != nil {
		return nil, wrap("head.json", err)
	}
	e.head = head
	return e, nil
}

func readHead(ctx context.Context, f Fetcher) (format.Head, error) {
	hb, err := f.Fetch(ctx, "head.json", format.MaxHeadSize)
	if err != nil {
		return format.Head{}, wrap("head.json", err)
	}
	head, err := format.DecodeHead(hb)
	if err != nil {
		return format.Head{}, wrap("head.json", err)
	}
	return head, nil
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
	return &Engine{fetcher: f, head: head, manifest: m, cache: map[string]*cached{}}, nil
}

// Manifest returns the verified manifest.
func (e *Engine) Manifest() *format.Manifest { return e.manifest }

// Cached reports whether a resident object with digest has been accepted.
func (e *Engine) Cached(digest string) bool { _, ok := e.cache[digest]; return ok }

// begin starts a request; end accepts its remaining objects only on success.
func (e *Engine) begin() { e.pending = map[string]*cached{} }

func (e *Engine) end(err error) {
	for k, c := range e.pending {
		if err != nil {
			e.removeCached(c)
		} else {
			c.pending = false
			e.cache[k] = c
		}
	}
	e.pending = nil
}

// load checks every referencing context, including cache hits. Evicted objects
// are fetched and digest-validated again. Oversized objects are never retained.
func (e *Engine) load(ctx context.Context, d format.Descriptor, check func(format.Record) error) (format.Record, error) {
	p := d.Path()
	if err := ctx.Err(); err != nil {
		return nil, wrap(p, err)
	}
	c, ok := e.cache[d.Digest]
	if !ok {
		c, ok = e.pending[d.Digest]
	}
	if ok && c.desc != d {
		return nil, &Error{Path: p, Code: format.CodeDescriptor, Err: fmt.Errorf("reference kind %d size %d/%d conflicts with loaded kind %d size %d/%d", d.Kind, d.StoredSize, d.DecodedSize, c.desc.Kind, c.desc.StoredSize, c.desc.DecodedSize)}
	}
	if !ok {
		b, err := e.fetcher.Fetch(ctx, p, int64(d.StoredSize))
		if err != nil {
			return nil, wrap(p, err)
		}
		if err := ctx.Err(); err != nil {
			return nil, wrap(p, err)
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return nil, wrap(p, err)
		}
		c = &cached{desc: d, rec: r}
	}
	if check != nil {
		if err := check(c.rec); err != nil {
			return nil, wrap(p, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, wrap(p, err)
	}
	if ok {
		e.touchCached(c)
	} else if e.pending != nil {
		e.retainPending(c)
	}
	return c.rec, nil
}

// tree describes the context of a directory tree.
type tree struct {
	leaf    format.Kind
	profile string
	field   string // sort-column field
}

func (t tree) docs() bool {
	return t.leaf == format.KindDocValues || t.leaf == format.KindQueryValues || t.leaf == format.KindFragmentRefs || t.leaf == format.KindSortValues
}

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
				return fmt.Errorf("%w: document values in a postings or filter tree", errInconsistent)
			}
			first, last = index.DocKey(leaf.Docs[0].DocID), index.DocKey(leaf.Docs[len(leaf.Docs)-1].DocID)
		case *format.FilterLeaf:
			if t.leaf != format.KindFilters {
				return fmt.Errorf("%w: filter leaf outside a filter tree", errInconsistent)
			}
			first, last = leaf.Memberships[0].Key(), leaf.Memberships[len(leaf.Memberships)-1].Key()
		case *format.QueryValues, *format.FragmentRefs, *format.SortValues:
			if r.Kind() != t.leaf {
				return fmt.Errorf("%w: wrong column kind", errInconsistent)
			}
			var err error
			first, last, err = e.checkColumn(t, r)
			if err != nil {
				return err
			}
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
		if depth > 32 {
			return nil, d, inconsistent(d.Path(), "directory deeper than 32 levels")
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
	profile   string
	wordCount uint32
	sorts     []format.SortField
	// generation is the digest of the manifest that produced the result.
	generation string
}

// Search runs a text query without filters, sort or facets.
func (e *Engine) Search(ctx context.Context, query, profile string) ([]Result, error) {
	resp, err := e.Query(ctx, Request{Text: query, Profile: profile})
	return resp.Results, err
}

// matchWords ranks complete matches, then filters before loading values.
// Results retain their unfiltered scores and counted positions.
func (e *Engine) matchWords(ctx context.Context, lang format.LanguageRoot, clauses []clause, fs *filterSets, filters []Filter) (results []Result, err error) {
	profile := lang.Profile
	m := &matcher{e: e, lang: lang, words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
	var units []hits
	for _, c := range clauses {
		u, err := m.units(ctx, c)
		if err != nil {
			return nil, err
		}
		units = append(units, u...)
	}
	wordCount := m.words
	for id, ds := range rank(units, lang, wordCount) {
		pass, err := fs.pass(ctx, filters, id)
		if err != nil {
			return nil, err
		}
		if !pass {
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
		v, err := e.queryValue(ctx, lang.Profile, results[i].DocID)
		if err != nil {
			return nil, err
		}
		if v.Language != profile || v.WordCount != wordCount[v.DocID] {
			return nil, inconsistent(e.manifest.Documents.Path(), "document %d values disagree with its postings", v.DocID)
		}
		results[i].setValues(v)
	}
	return results, nil
}

func (r *Result) setValues(v format.DocValue) {
	r.profile, r.wordCount = v.Language, v.WordCount
	r.URL = v.URL
	r.fragment = format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize}
	r.sorts = v.Sorts
}

func (e *Engine) term(ctx context.Context, lang format.LanguageRoot, key string) (*format.TermPostings, error) {
	if lang.Postings == (format.Descriptor{}) {
		return nil, nil
	}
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
	if err := e.refresh(ctx); err != nil {
		return nil, err
	}
	if err := e.current(r); err != nil {
		return nil, err
	}
	e.begin()
	defer func() {
		if err != nil {
			f = nil
		}
		e.end(err)
	}()
	if e.manifest.Schema == format.ColumnManifestSchema {
		r.fragment, err = e.fragmentRef(ctx, r.profile, r.DocID)
		if err != nil {
			return nil, err
		}
	}
	rec, err := e.load(ctx, r.fragment, func(rec format.Record) error {
		f, ok := rec.(*format.Fragment)
		if !ok {
			return fmt.Errorf("%w: expected a fragment", errInconsistent)
		}
		if e.manifest.Schema == format.ColumnManifestSchema && len(f.Spans) != int(r.wordCount) {
			return fmt.Errorf("%w: fragment word count", errInconsistent)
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

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *Engine) verify(ctx context.Context) (paths []string, err error) {
	if e.manifest.Schema == format.ColumnManifestSchema {
		return e.verifyColumns(ctx)
	}
	e.begin()
	defer func() { e.end(err) }()
	paths = []string{"head.json", e.head.Manifest.Path}
	values := map[uint32]format.DocValue{}
	postingWords := map[string]map[uint32]uint32{}
	rooted := map[string]bool{}
	// Filter keys and profile of each document named by a membership.
	filterKeys := map[uint32]map[string]bool{}
	filterProfile := map[uint32]map[string]bool{}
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
			case *format.FilterLeaf:
				for _, m := range leaf.Memberships {
					for _, id := range m.IDs() {
						if filterKeys[id] == nil {
							filterKeys[id] = map[string]bool{}
						}
						filterKeys[id][m.Key()] = true
						if filterProfile[id] == nil {
							filterProfile[id] = map[string]bool{}
						}
						filterProfile[id][t.profile] = true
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
		if l.Filters != nil {
			if err := walk(*l.Filters, tree{leaf: format.KindFilters, profile: l.Profile}, nil); err != nil {
				return nil, err
			}
		}
		rooted[l.Profile] = true
	}
	for id, profiles := range filterProfile {
		v, ok := values[id]
		if !ok || len(profiles) != 1 || !profiles[v.Language] {
			return nil, inconsistent(e.head.Manifest.Path, "filter document %d is a member in profiles %v but has values in %q", id, sortedSet(profiles), v.Language)
		}
	}
	used := map[string]bool{}
	for _, v := range values {
		if err := e.checkSorts(v, used); err != nil {
			return nil, wrap(e.manifest.Documents.Path(), err)
		}
	}
	for f := range e.manifest.Sorts {
		if !used[f] {
			return nil, inconsistent(e.head.Manifest.Path, "manifest sort field %q is used by no document", f)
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
			if !rooted[v.Language] {
				return nil
			}
			n := 0
			for _, x := range f.Filters {
				for _, val := range x.Values {
					if !filterKeys[id][format.FilterKey(x.Field, val)] {
						return fmt.Errorf("%w: fragment of document %d lists filter %q %q without a membership", errInconsistent, id, x.Field, val)
					}
					n++
				}
			}
			if n != len(filterKeys[id]) {
				return fmt.Errorf("%w: document %d has %d filter memberships, its fragment lists %d", errInconsistent, id, len(filterKeys[id]), n)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		paths = append(paths, r.fragment.Path())
	}
	for _, r := range e.manifest.Client {
		b, err := e.fetcher.Fetch(ctx, r.Path, int64(r.Size))
		if err != nil {
			return nil, wrap(r.Path, err)
		}
		sum := sha256.Sum256(b)
		if uint32(len(b)) != r.Size || hex.EncodeToString(sum[:]) != r.Digest {
			return nil, &Error{Path: r.Path, Code: format.CodeDigest, Err: errors.New("client asset does not match the manifest")}
		}
		paths = append(paths, r.Path)
	}
	sort.Strings(paths)
	return paths, nil
}
