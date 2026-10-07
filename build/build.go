// Package build applies explicit changes to private state and stages the
// objects of a candidate generation without remote I/O.
package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// Upsert inserts or replaces one record.
type Upsert struct {
	SourceKey  string
	URL        string
	Title      string
	Extraction analysis.Extraction
}

// Change is an upsert or, when Remove is set, a removal of that key.
type Change struct {
	Upsert *Upsert
	Remove string
}

// Upload is one file to publish.
type Upload struct {
	Path         string `json:"path"`
	Size         uint32 `json:"size"`
	SHA256       string `json:"sha256"`
	ContentType  string `json:"content_type"`
	CacheControl string `json:"cache_control"`
}

// Counters report the work of one Prepare.
type Counters struct {
	// CorpusScans and CorpusRecordsRead report full live-record derivation passes.
	CorpusScans                      int   `json:"corpus_scans"`
	CorpusRecordsRead                int   `json:"corpus_records_read"`
	FieldValidationDocumentsAnalysed int   `json:"field_validation_documents_analysed"`
	FieldDocumentsAnalysed           int   `json:"field_documents_analysed"`
	LegacyPostingsProfilesRebuilt    int   `json:"legacy_postings_profiles_rebuilt"`
	FieldLexicalLeavesEncoded        int   `json:"field_lexical_leaves_encoded"`
	FieldPostingBlocksEncoded        int   `json:"field_posting_blocks_encoded"`
	FieldStatsBucketsEncoded         int   `json:"field_stats_buckets_encoded"`
	FieldPostingsConstructed         int   `json:"field_postings_constructed"`
	FieldTreesRebuilt                int   `json:"field_trees_rebuilt"`
	FieldProfilesRebuilt             int   `json:"field_profiles_rebuilt"`
	DocumentsAnalysed                int   `json:"documents_analysed"`
	DocumentsSkipped                 int   `json:"documents_skipped"`
	RecordsRead                      int   `json:"records_read"`
	LeavesEncoded                    int   `json:"leaves_encoded"`
	DirectoriesEncoded               int   `json:"directories_encoded"`
	ObjectsStaged                    int   `json:"objects_staged"`
	BytesStaged                      int64 `json:"bytes_staged"`
}

// Plan is a candidate generation and its private publication plan.
type Plan struct {
	Unchanged  bool           `json:"unchanged"`
	Lineage    string         `json:"lineage"`
	Revision   uint64         `json:"revision"`
	Parent     format.FileRef `json:"parent"`
	ParentHead []byte         `json:"parent_head,omitempty"`
	Manifest   format.FileRef `json:"manifest"`
	Head       []byte         `json:"head,omitempty"`
	// Uploads lists new files, the manifest last.
	Uploads []Upload `json:"uploads"`
	// Reused lists files of the candidate taken from the parent.
	Reused []string `json:"reused"`
	// Obsolete lists parent files the candidate no longer references; they
	// are for the private cleanup plan only.
	Obsolete  []string     `json:"obsolete"`
	Counters  Counters     `json:"counters"`
	Candidate *state.State `json:"-"`
}

// ObjectSink stores staged bytes.
type ObjectSink interface {
	Put(path string, b []byte) error
}

// ObjectSource returns staged bytes.
type ObjectSource interface {
	Get(path string) ([]byte, error)
}

// MemorySink stages bytes in memory.
type MemorySink map[string][]byte

// Put implements ObjectSink.
func (m MemorySink) Put(p string, b []byte) error { m[p] = b; return nil }

// Get implements ObjectSource.
func (m MemorySink) Get(p string) ([]byte, error) {
	b, ok := m[p]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, os.ErrNotExist)
	}
	return b, nil
}

// DirSink stages bytes under a private directory.
type DirSink string

// Put implements ObjectSink.
func (d DirSink) Put(p string, b []byte) error {
	full := filepath.Join(string(d), filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, b, 0o644)
}

// Get implements ObjectSource.
func (d DirSink) Get(p string) ([]byte, error) {
	return os.ReadFile(filepath.Join(string(d), filepath.FromSlash(p)))
}

// Metadata returns a public file's content type and cache policy.
func Metadata(p string) (contentType, cacheControl string) {
	switch {
	case p == "head.json":
		return "application/json", "no-cache, must-revalidate"
	case strings.HasPrefix(p, "manifests/"):
		return "application/json", "public, max-age=31536000, immutable"
	case format.IsClientPath(p) && strings.HasSuffix(p, ".js"):
		return "text/javascript; charset=utf-8", "public, max-age=31536000, immutable"
	case format.IsClientPath(p) && strings.HasSuffix(p, ".wasm"):
		return "application/wasm", "public, max-age=31536000, immutable"
	default:
		return "application/octet-stream", "public, max-age=31536000, immutable"
	}
}

// Failure codes.
const (
	CodeInvalidState      format.Code = "invalid_state"
	CodeRevisionExhausted format.Code = "revision_exhausted"
	CodeEmptyGeneration   format.Code = "empty_generation"
	CodeSortTypeConflict  format.Code = "sort_type_conflict"
)

// Error is a build failure with a code.
type Error struct {
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("build: %s: %v", e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a build error, or "".
func CodeOf(err error) format.Code {
	var be *Error
	if errors.As(err, &be) {
		return be.Code
	}
	return ""
}

// Fingerprint returns a record's search fingerprint.
func Fingerprint(u Upsert) string {
	b, err := json.Marshal(struct {
		Analyser   string              `json:"analyser"`
		URL        string              `json:"url"`
		Title      string              `json:"title"`
		Extraction analysis.Extraction `json:"extraction"`
	}{analysis.AnalyserVersion, u.URL, u.Title, u.Extraction})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Defaults fills zero options.
func Defaults(o state.Options) state.Options {
	if o.LeafBytes <= 0 {
		o.LeafBytes = index.DefaultLeafBytes
	}
	if o.DocsPerLeaf <= 0 {
		o.DocsPerLeaf = index.DefaultDocsPerLeaf
	}
	if o.Fanout < 2 {
		o.Fanout = index.DefaultFanout
	}
	return o
}

type preparer struct {
	cand       *state.State
	parent     *state.State
	sink       ObjectSink
	plan       *Plan
	encoded    map[string][]byte
	statsRoots map[string]format.Descriptor
	// client lists the client assets of the candidate, if any.
	client []format.FileRef
}

// Option configures Prepare.
type Option func(*config)

type config struct {
	client          []format.ClientFile
	fieldsRequested bool
	metadata        []string
}

// WithClient publishes the browser client assets with the generation
// (TSURI-012.3).
func WithClient(files []format.ClientFile) Option {
	return func(c *config) { c.client = files }
}

// PrepareStore loads the published state from store, or starts lineage
// when none exists, and prepares changes. It fails when the store's
// journal blocks publication.
func PrepareStore(ctx context.Context, store state.DirStore, lineage string, opt state.Options, changes []Change, sink ObjectSink, opts ...Option) (*Plan, error) {
	if err := store.CheckNotBlocked(); err != nil {
		return nil, err
	}
	st, ok, err := store.Published()
	if err != nil {
		return nil, err
	}
	if !ok {
		st = state.New(lineage, Defaults(opt))
	} else if st.Lineage != lineage {
		return nil, fmt.Errorf("build: state lineage %q, requested %q", st.Lineage, lineage)
	}
	return Prepare(ctx, st, changes, sink, opts...)
}

// Prepare applies changes to a copy of st and stages new objects in sink.
// It does not modify st.
func Prepare(ctx context.Context, st *state.State, changes []Change, sink ObjectSink, opts ...Option) (*Plan, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	publicFields := cfg.fieldsRequested || (st.FieldTrees != nil && st.FieldTrees.Published)
	if publicFields && !cfg.fieldsRequested {
		cfg.metadata = append([]string{}, st.FieldTrees.Metadata...)
	}
	if publicFields {
		sort.Strings(cfg.metadata)
		if _, err := index.AnalyseDocumentFields(index.Document{}, cfg.metadata); err != nil {
			return nil, err
		}
	}
	migrateFields := publicFields && (st.FieldTrees == nil || !st.FieldTrees.Published || !reflect.DeepEqual(cfg.metadata, st.FieldTrees.Metadata))
	repairFieldInventory := publicFields && st.FieldTrees != nil && (st.FieldTrees.ProfileObjects == nil || st.FieldTrees.Documents == nil || st.FieldTrees.FieldObjects == nil || st.FieldTrees.StatsBuckets == nil || st.FieldTrees.HotBlocks == nil || st.FieldTrees.LexicalLeaves == nil)
	p := &preparer{cand: st.Clone(), parent: st, sink: sink, encoded: map[string][]byte{}}
	if cfg.client != nil {
		refs, err := format.ClientRefs(cfg.client)
		if err != nil {
			return nil, fmt.Errorf("build: client: %w", err)
		}
		p.client = refs
		for _, f := range cfg.client {
			for _, r := range refs {
				if strings.HasSuffix(r.Path, "/"+f.Name) {
					p.encoded[r.Path] = f.Data
				}
			}
		}
	}
	p.cand.Options = Defaults(p.cand.Options)
	if err := p.cand.Validate(); err != nil {
		return nil, &Error{CodeInvalidState, err}
	}
	fieldValidationDocuments := 0
	// Cached analyses are reusable only after independent source reconstruction.
	if st.FieldTrees != nil && st.FieldTrees.Documents != nil {
		if _, err := CheckFieldTrees(st); err != nil {
			return nil, &Error{Code: CodeInvalidState, Err: fmt.Errorf("field analysis checkpoint: %w", err)}
		}
		fieldValidationDocuments = len(st.Docs)
	}
	if st.Revision == math.MaxUint64 {
		return nil, &Error{CodeRevisionExhausted, fmt.Errorf("lineage %s is at the last revision; start a new lineage", st.Lineage)}
	}
	p.plan = &Plan{Lineage: st.Lineage, Revision: st.Revision, Parent: st.Manifest, ParentHead: st.Head}
	p.plan.Counters.FieldValidationDocumentsAnalysed = fieldValidationDocuments
	migratePostings := st.Options.PostingsLayout != state.HotPostingsLayout
	p.cand.Options.PostingsLayout = state.HotPostingsLayout
	migrateStats := st.QueryStats == nil
	if migrateStats {
		p.cand.QueryStats = map[string]map[uint32]format.DirEntry{}
	}

	final := map[string]Change{}
	for _, c := range changes {
		key := c.Remove
		if c.Upsert != nil {
			if c.Remove != "" {
				return nil, errors.New("build: a change is both an upsert and a removal")
			}
			key = c.Upsert.SourceKey
			if c.Upsert.URL == "" {
				return nil, fmt.Errorf("build: record %q has no URL", key)
			}
		}
		if key == "" {
			return nil, errors.New("build: empty source key")
		}
		final[key] = c
	}
	keys := make([]string, 0, len(final))
	for k := range final {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Allocate IDs for new live keys in ascending key order.
	for _, k := range keys {
		if final[k].Upsert == nil {
			continue
		}
		if _, ok := p.cand.IDs[k]; ok {
			continue
		}
		if p.cand.Exhausted {
			return nil, errors.New("build: document IDs exhausted")
		}
		p.cand.IDs[k] = p.cand.NextID
		if p.cand.NextID == math.MaxUint32 {
			p.cand.Exhausted = true
		} else {
			p.cand.NextID++
		}
	}

	dirtyFieldProfiles := map[string]bool{}
	dirtyKeys := map[string]map[string]bool{}
	dirtyBuckets := map[uint32]bool{}
	dirty := func(a analysis.Analysis) {
		if dirtyKeys[a.Profile] == nil {
			dirtyKeys[a.Profile] = map[string]bool{}
		}
		for _, t := range a.Terms {
			dirtyKeys[a.Profile][t.Key] = true
		}
	}
	dirtyFilters := map[string]map[string]bool{}
	dirtyF := func(profile string, e analysis.Extraction) {
		for _, k := range filterKeys(e) {
			if dirtyFilters[profile] == nil {
				dirtyFilters[profile] = map[string]bool{}
			}
			dirtyFilters[profile][k] = true
		}
	}
	bucket := func(id uint32) uint32 { return id / uint32(p.cand.Options.DocsPerLeaf) }
	for _, k := range keys {
		c := final[k]
		id, known := p.cand.IDs[k]
		old := p.cand.Docs[id]
		if !known {
			old = nil
		}
		if c.Upsert == nil {
			if old != nil {
				dirtyFieldProfiles[old.Analysis.Profile] = true
				dirty(old.Analysis)
				dirtyF(old.Analysis.Profile, old.Extraction)
				dirtyBuckets[bucket(id)] = true
				delete(p.cand.Docs, id)
			}
			continue
		}
		fp := Fingerprint(*c.Upsert)
		if old != nil && old.Fingerprint == fp {
			p.plan.Counters.DocumentsSkipped++
			continue
		}
		if old != nil {
			dirtyFieldProfiles[old.Analysis.Profile] = true
		}
		a := analysis.AnalyseDocument(c.Upsert.Extraction)
		dirtyFieldProfiles[a.Profile] = true
		p.plan.Counters.DocumentsAnalysed++
		if old != nil {
			dirty(old.Analysis)
			dirtyF(old.Analysis.Profile, old.Extraction)
		}
		dirty(a)
		dirtyF(a.Profile, c.Upsert.Extraction)
		dirtyBuckets[bucket(id)] = true
		frag, err := p.encode(fragment(id, c.Upsert))
		if err != nil {
			return nil, fmt.Errorf("build: fragment of %q: %w", k, err)
		}
		p.cand.Docs[id] = &state.Doc{ID: id, SourceKey: k, URL: c.Upsert.URL, Title: c.Upsert.Title, Fingerprint: fp,
			Extraction: c.Upsert.Extraction, Analysis: a, Fragment: frag}
	}
	urls := map[string]uint32{}
	for id, d := range p.cand.Docs {
		if other, dup := urls[d.URL]; dup {
			return nil, fmt.Errorf("build: documents %d and %d share URL %q", other, id, d.URL)
		}
		urls[d.URL] = id
	}
	if _, err := SortTypes(p.cand.Docs); err != nil {
		return nil, err
	}
	if migratePostings {
		p.cand.Postings = map[string]map[string]format.DirEntry{}
		p.cand.Bounds = map[string][]string{}
		for _, document := range p.cand.Docs {
			dirty(document.Analysis)
		}
	}
	if !migrateFields && !repairFieldInventory && !migratePostings && !migrateStats && len(dirtyKeys) == 0 && len(dirtyBuckets) == 0 && len(dirtyFilters) == 0 && st.QueryValues != nil && slices.Equal(p.client, st.Client) {
		p.plan.Unchanged = true
		p.plan.Manifest = st.Manifest
		return p.plan, nil
	}
	if len(p.cand.Docs) == 0 {
		return nil, &Error{CodeEmptyGeneration, errors.New("a generation needs at least one live document; remove the search output to retire the index")}
	}

	profiles := make([]string, 0, len(dirtyKeys))
	for pr := range dirtyKeys {
		profiles = append(profiles, pr)
	}
	sort.Strings(profiles)
	for _, pr := range profiles {
		if publicFields {
			continue
		}
		p.plan.Counters.LegacyPostingsProfilesRebuilt++
		if err := p.postings(pr, dirtyKeys[pr]); err != nil {
			return nil, fmt.Errorf("build: profile %s: %w", pr, err)
		}
	}
	// Migration materialises filters previously hidden by an empty
	// vocabulary, including profiles untouched by this batch.
	full := map[string]bool{}
	if st.QueryValues == nil {
		for _, d := range p.cand.Docs {
			full[d.Analysis.Profile] = true
		}
	}
	for _, m := range []map[string]map[string]format.DirEntry{st.Postings, p.cand.Postings} {
		for pr := range m {
			if (len(st.Postings[pr]) > 0) != (len(p.cand.Postings[pr]) > 0) {
				full[pr] = true
			}
		}
	}
	profiles = profiles[:0]
	for pr := range dirtyFilters {
		profiles = append(profiles, pr)
	}
	for pr := range full {
		if dirtyFilters[pr] == nil {
			profiles = append(profiles, pr)
		}
	}
	sort.Strings(profiles)
	for _, pr := range profiles {
		if err := p.filters(pr, dirtyFilters[pr], full[pr]); err != nil {
			return nil, fmt.Errorf("build: profile %s filters: %w", pr, err)
		}
	}
	// Current v4 emission cannot carry a checkpoint derived from an older corpus.
	var cachedFieldDocuments map[uint32]state.FieldDocumentAnalysis
	if p.cand.FieldTrees != nil {
		cachedFieldDocuments = p.cand.FieldTrees.Documents
	}
	p.cand.FieldTrees = nil
	if err := p.columns(); err != nil {
		return nil, err
	}
	if publicFields {
		checkpoint, files, analysed, rebuilt, err := prepareIncrementalFields(p.cand, st, cfg.metadata, dirtyFieldProfiles, migrateFields, cachedFieldDocuments, &p.plan.Counters.FieldTreesRebuilt, &p.plan.Counters.FieldStatsBucketsEncoded, &p.plan.Counters.FieldPostingBlocksEncoded, &p.plan.Counters.FieldLexicalLeavesEncoded, &p.plan.Counters.FieldPostingsConstructed)
		if err != nil {
			return nil, err
		}
		p.plan.Counters.FieldDocumentsAnalysed += analysed
		p.plan.Counters.FieldProfilesRebuilt += rebuilt

		checkpoint.Published = true
		p.cand.FieldTrees = checkpoint
		p.cand.Postings = map[string]map[string]format.DirEntry{}
		p.cand.Bounds = map[string][]string{}
		for path, data := range files {
			p.encoded[path] = data
		}
	}
	if err := p.manifest(); err != nil {
		return nil, err
	}
	p.plan.Candidate = p.cand
	return p.plan, nil
}

func fragment(id uint32, u *Upsert) *format.Fragment {
	f := &format.Fragment{DocID: id, URL: u.URL, Title: u.Title, Text: u.Extraction.DisplayText}
	for _, t := range u.Extraction.Tokens {
		f.Spans = append(f.Spans, format.Span{Start: t.Start, End: t.End})
	}
	for _, an := range u.Extraction.Anchors {
		f.Anchors = append(f.Anchors, format.FragmentAnchor{ID: an.ID, Element: an.Element, Text: an.Text, Start: an.StartPosition, End: an.EndPosition})
	}
	if fs := u.Extraction.Fields; fs != nil {
		for _, k := range sortedKeys(fs.Meta) {
			f.Meta = append(f.Meta, format.MetaField{Key: k, Value: fs.Meta[k]})
		}
		for _, k := range sortedKeys(fs.Filters) {
			values := append([]string(nil), fs.Filters[k]...)
			sort.Strings(values)
			f.Filters = append(f.Filters, format.FragmentFilter{Field: k, Values: values})
		}
	}
	return f
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// filterKeys returns an extraction's filter keys.
func filterKeys(e analysis.Extraction) []string {
	if e.Fields == nil {
		return nil
	}
	var keys []string
	for f, values := range e.Fields.Filters {
		for _, v := range values {
			keys = append(keys, format.FilterKey(f, v))
		}
	}
	return keys
}

// sortFields returns a document's sort values in field order.
func sortFields(e analysis.Extraction) []format.SortField {
	if e.Fields == nil {
		return nil
	}
	var out []format.SortField
	for _, k := range sortedKeys(e.Fields.Sorts) {
		v := e.Fields.Sorts[k]
		t := format.SortTypeString
		if v.Type == analysis.SortNumber {
			t = format.SortTypeNumber
		}
		out = append(out, format.SortField{Field: k, Type: t, Value: v.Value})
	}
	return out
}

// SortTypes returns the type of each live sort field. Two live documents
// with different types for one field fail with sort_type_conflict
// (TSURI-009.17).
func SortTypes(docs map[uint32]*state.Doc) (map[string]string, error) {
	types := map[string]string{}
	owner := map[string]uint32{}
	ids := make([]uint32, 0, len(docs))
	for id := range docs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		e := docs[id].Extraction
		if e.Fields == nil {
			continue
		}
		for f, v := range e.Fields.Sorts {
			if v.Type != analysis.SortNumber && v.Type != analysis.SortString {
				return nil, &Error{CodeInvalidState, fmt.Errorf("document %d sort %q has type %q", id, f, v.Type)}
			}
			if t, ok := types[f]; ok && t != v.Type {
				return nil, &Error{CodeSortTypeConflict, fmt.Errorf("sort field %q is a %s in %q and a %s in %q", f, t, docs[owner[f]].SourceKey, v.Type, docs[id].SourceKey)}
			}
			types[f], owner[f] = v.Type, id
		}
	}
	return types, nil
}

// filterMembers maps each filter key of profile's live documents to their
// ascending IDs, including profiles without searchable tokens.
func filterMembers(st *state.State, profile string) map[string][]uint32 {
	members := map[string][]uint32{}
	for id, d := range st.Docs {
		if d.Analysis.Profile != profile {
			continue
		}
		for _, k := range filterKeys(d.Extraction) {
			members[k] = append(members[k], id)
		}
	}
	for _, ids := range members {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	return members
}

// memberships returns the filter-leaf memberships of keys, which must be
// ascending.
func memberships(keys []string, members map[string][]uint32) []format.FilterMembership {
	out := make([]format.FilterMembership, 0, len(keys))
	for _, k := range keys {
		field, value, _ := strings.Cut(k, "\x00")
		ids := members[k]
		docs := make([]uint32, len(ids))
		var prev uint32
		for i, id := range ids {
			docs[i] = id - prev
			prev = id
		}
		out = append(out, format.FilterMembership{Field: field, Value: value, Docs: docs})
	}
	return out
}

func (p *preparer) encode(r format.Record) (format.Descriptor, error) {
	stored, d, err := format.Encode(r)
	if err != nil {
		return d, err
	}
	p.encoded[d.Path()] = stored
	return d, nil
}

func entry(low, high string, d format.Descriptor) format.DirEntry {
	return format.DirEntry{Low: low, High: high, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
}

// postings rebuilds every range of profile that contains a dirty key.
func (p *preparer) postings(profile string, dirty map[string]bool) error {
	if len(p.cand.Bounds[profile]) == 0 {
		p.cand.Bounds[profile] = []string{""}
	}
	if p.cand.Postings[profile] == nil {
		p.cand.Postings[profile] = map[string]format.DirEntry{}
	}
	// Reverse memberships of the profile's live documents.
	members := map[string][]uint32{}
	for id, d := range p.cand.Docs {
		if d.Analysis.Profile != profile {
			continue
		}
		seen := map[string]bool{}
		for _, t := range d.Analysis.Terms {
			if !seen[t.Key] {
				seen[t.Key] = true
				members[t.Key] = append(members[t.Key], id)
			}
		}
	}
	allKeys := make([]string, 0, len(members))
	for k := range members {
		allKeys = append(allKeys, k)
	}
	sort.Strings(allKeys)

	ranges := map[string]bool{}
	for k := range dirty {
		ranges[p.cand.Range(profile, k)] = true
	}
	bounds := make([]string, 0, len(ranges))
	for b := range ranges {
		bounds = append(bounds, b)
	}
	sort.Strings(bounds)
	for _, b := range bounds {
		next, ok := p.nextBound(profile, b)
		lo := sort.SearchStrings(allKeys, b)
		hi := len(allKeys)
		if ok {
			hi = sort.SearchStrings(allKeys, next)
		}
		inRange := allKeys[lo:hi]
		delete(p.cand.Postings[profile], b)
		if len(inRange) == 0 {
			continue
		}
		want := map[string]bool{}
		docSet := map[uint32]bool{}
		for _, k := range inRange {
			want[k] = true
			for _, id := range members[k] {
				docSet[id] = true
			}
		}
		var docs []index.Analysed
		for id := range docSet {
			a := p.cand.Docs[id].Analysis
			var terms []analysis.Term
			for _, t := range a.Terms {
				if want[t.Key] {
					terms = append(terms, t)
				}
			}
			a.Terms = terms
			docs = append(docs, index.Analysed{ID: id, Analysis: a})
		}
		p.plan.Counters.RecordsRead += len(docs)
		terms, err := index.Postings(docs)
		if err != nil {
			return err
		}
		if err := p.emit(profile, b, docs[0].Analysis, terms); err != nil {
			return err
		}
	}
	if len(p.cand.Postings[profile]) == 0 {
		delete(p.cand.Postings, profile)
	}
	return nil
}

// filters rebuilds every filter range of profile that contains a dirty
// filter key (TSURI-007.7a).
func (p *preparer) filters(profile string, dirty map[string]bool, full bool) error {
	if full {
		delete(p.cand.Filters, profile)
		delete(p.cand.FilterBounds, profile)
		dirty = map[string]bool{"": true}
	}
	if p.cand.FilterBounds == nil {
		p.cand.FilterBounds = map[string][]string{}
	}
	if p.cand.Filters == nil {
		p.cand.Filters = map[string]map[string]format.DirEntry{}
	}
	if len(p.cand.FilterBounds[profile]) == 0 {
		p.cand.FilterBounds[profile] = []string{""}
	}
	if p.cand.Filters[profile] == nil {
		p.cand.Filters[profile] = map[string]format.DirEntry{}
	}
	members := filterMembers(p.cand, profile)
	allKeys := sortedKeys(members)
	ranges := map[string]bool{}
	for k := range dirty {
		ranges[p.cand.FilterRange(profile, k)] = true
	}
	for _, b := range sortedKeys(ranges) {
		bs := p.cand.FilterBounds[profile]
		i := sort.SearchStrings(bs, b)
		lo, hi := sort.SearchStrings(allKeys, b), len(allKeys)
		if i+1 < len(bs) {
			hi = sort.SearchStrings(allKeys, bs[i+1])
		}
		delete(p.cand.Filters[profile], b)
		if lo == hi {
			continue
		}
		p.plan.Counters.RecordsRead += hi - lo
		if err := p.emitFilters(profile, b, memberships(allKeys[lo:hi], members)); err != nil {
			return err
		}
	}
	if len(p.cand.Filters[profile]) == 0 {
		delete(p.cand.Filters, profile)
		delete(p.cand.FilterBounds, profile)
	}
	if len(p.cand.Filters) == 0 {
		p.cand.Filters, p.cand.FilterBounds = nil, nil
	}
	return nil
}

// emitFilters encodes ms as the filter leaf of range bound, splitting an
// oversized leaf like emit.
func (p *preparer) emitFilters(profile, bound string, ms []format.FilterMembership) error {
	sizes := make([]int, len(ms))
	total := 0
	for i, m := range ms {
		n, err := format.PayloadSize(m)
		if err != nil {
			return err
		}
		sizes[i] = n
		total += n
	}
	if total > p.cand.Options.LeafBytes && len(ms) > 1 {
		k, run := 1, sizes[0]
		for ; k < len(ms)-1 && run+sizes[k] <= total/2; k++ {
			run += sizes[k]
		}
		split := ms[k].Key()
		bs := p.cand.FilterBounds[profile]
		i := sort.SearchStrings(bs, split)
		p.cand.FilterBounds[profile] = append(bs[:i], append([]string{split}, bs[i:]...)...)
		if err := p.emitFilters(profile, bound, ms[:k]); err != nil {
			return err
		}
		return p.emitFilters(profile, split, ms[k:])
	}
	d, err := p.encode(&format.FilterLeaf{Memberships: ms})
	if err != nil {
		return err
	}
	p.plan.Counters.LeavesEncoded++
	p.cand.Filters[profile][bound] = entry(ms[0].Key(), ms[len(ms)-1].Key(), d)
	return nil
}

func (p *preparer) nextBound(profile, b string) (string, bool) {
	bs := p.cand.Bounds[profile]
	i := sort.SearchStrings(bs, b)
	if i+1 < len(bs) {
		return bs[i+1], true
	}
	return "", false
}

// emit encodes terms as the leaf of range bound, splitting an oversized
// leaf at the term where the cumulative payload first passes half.
func (p *preparer) emit(profile, bound string, a analysis.Analysis, terms []format.TermPostings) error {
	sizes := make([]int, len(terms))
	total := 0
	hasHot := false
	for i, t := range terms {
		hot, err := index.HotPostings(a.Version, a.Profile, t, p.cand.Options.LeafBytes)
		if err != nil {
			return err
		}
		hasHot = hasHot || hot
		n, err := format.PayloadSize(t)
		if err != nil {
			return err
		}
		sizes[i] = n
		total += n
	}
	if (total > p.cand.Options.LeafBytes || hasHot) && len(terms) > 1 {
		k, run := 1, sizes[0]
		for ; k < len(terms)-1 && run+sizes[k] <= total/2; k++ {
			run += sizes[k]
		}
		split := terms[k].Key
		bs := p.cand.Bounds[profile]
		i := sort.SearchStrings(bs, split)
		p.cand.Bounds[profile] = append(bs[:i], append([]string{split}, bs[i:]...)...)
		if err := p.emit(profile, bound, a, terms[:k]); err != nil {
			return err
		}
		return p.emit(profile, split, a, terms[k:])
	}
	if len(terms) == 1 {
		hot, err := index.HotPostings(a.Version, a.Profile, terms[0], p.cand.Options.LeafBytes)
		if err != nil {
			return err
		}
		if hot {
			tree, err := index.AssemblePostings(a.Version, a.Profile, terms[0], p.cand.Options.LeafBytes, p.cand.Options.DocsPerLeaf, p.cand.Options.Fanout)
			if err != nil {
				return err
			}
			for path, data := range tree.Files {
				p.encoded[path] = data
			}
			p.plan.Counters.LeavesEncoded++
			p.cand.Postings[profile][bound] = entry(terms[0].Key, terms[0].Key, tree.Root)
			return nil
		}
	}
	d, err := p.encode(&format.PostingsLeaf{Analyser: a.Version, Profile: a.Profile, Terms: terms})
	if err != nil {
		return err
	}
	p.plan.Counters.LeavesEncoded++
	p.cand.Postings[profile][bound] = entry(terms[0].Key, terms[len(terms)-1].Key, d)
	return nil
}

func (p *preparer) docValues(b uint32) error {
	n := uint32(p.cand.Options.DocsPerLeaf)
	var vals []format.DocValue
	for id, d := range p.cand.Docs {
		if id/n == b {
			vals = append(vals, format.DocValue{DocID: id, Language: d.Analysis.Profile, URL: d.URL, WordCount: d.Analysis.WordCount,
				Fragment: d.Fragment.Digest, FragStored: d.Fragment.StoredSize, FragSize: d.Fragment.DecodedSize, Sorts: sortFields(d.Extraction)})
		}
	}
	delete(p.cand.DocValues, b)
	if len(vals) == 0 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i].DocID < vals[j].DocID })
	d, err := p.encode(&format.DocValues{Docs: vals})
	if err != nil {
		return err
	}
	p.plan.Counters.LeavesEncoded++
	p.cand.DocValues[b] = entry(index.DocKey(vals[0].DocID), index.DocKey(vals[len(vals)-1].DocID), d)
	return nil
}

// directory groups entries into levels until one root remains.
func (p *preparer) directory(entries []format.DirEntry) (format.Descriptor, error) {
	fan := p.cand.Options.Fanout
	for {
		if len(entries) <= fan {
			p.plan.Counters.DirectoriesEncoded++
			return p.encode(&format.Directory{Entries: entries})
		}
		var parents []format.DirEntry
		for i := 0; i < len(entries); i += fan {
			group := entries[i:min(i+fan, len(entries))]
			d, err := p.encode(&format.Directory{Entries: group})
			if err != nil {
				return d, err
			}
			p.plan.Counters.DirectoriesEncoded++
			parents = append(parents, entry(group[0].Low, group[len(group)-1].High, d))
		}
		entries = parents
	}
}

// materialiseHotClosure reconstructs reused hot dependencies from live analyses.
// This safety baseline is corpus-wide; immutable descriptors still reuse bytes.
func (p *preparer) materialiseHotClosure(profile string, e format.DirEntry) error {
	var docs []index.Analysed
	for id, document := range p.cand.Docs {
		if document.Analysis.Profile != profile {
			continue
		}
		a := document.Analysis
		var terms []analysis.Term
		for _, term := range a.Terms {
			if term.Key == e.Low {
				terms = append(terms, term)
			}
		}
		if len(terms) != 0 {
			a.Terms = terms
			docs = append(docs, index.Analysed{ID: id, Analysis: a})
		}
	}
	terms, err := index.Postings(docs)
	if err != nil || len(terms) != 1 {
		return fmt.Errorf("build: hot key %q live terms: %v", e.Low, err)
	}
	tree, err := index.AssemblePostings(p.cand.Analyser, profile, terms[0], p.cand.Options.LeafBytes, p.cand.Options.DocsPerLeaf, p.cand.Options.Fanout)
	if err != nil {
		return err
	}
	if tree.Root != e.Descriptor() {
		return fmt.Errorf("build: hot key %q differs from live analyses", e.Low)
	}
	for path, data := range tree.Files {
		p.encoded[path] = data
	}
	return nil
}

func (p *preparer) manifest() error {
	c := p.cand
	m := &format.Manifest{
		Schema: format.QueryManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor},
		Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: c.Lineage, Revision: c.Revision + 1,
	}
	if c.FieldTrees != nil && c.FieldTrees.Published {
		m.Schema = format.FieldManifestSchema
	}
	inventory := map[string]uint32{}
	add := func(d format.Descriptor) { inventory[d.Path()] = d.StoredSize }

	var err error
	for _, d := range c.Docs {
		add(d.Fragment)
	}
	var profiles []string
	for pr := range c.QueryValues {
		profiles = append(profiles, pr)
	}
	sort.Strings(profiles)
	for _, pr := range profiles {
		var bounds []string
		for b := range c.Postings[pr] {
			bounds = append(bounds, b)
		}
		sort.Strings(bounds)
		var entries []format.DirEntry
		for _, b := range bounds {
			if c.Postings[pr][b].Kind == format.KindPostingsRoot {
				if err := p.materialiseHotClosure(pr, c.Postings[pr][b]); err != nil {
					return err
				}
			}
			entries = append(entries, c.Postings[pr][b])
			add(c.Postings[pr][b].Descriptor())
		}
		var root format.Descriptor
		if len(entries) > 0 {
			var err error
			root, err = p.directory(entries)
			if err != nil {
				return err
			}
		}
		var docs uint32
		var words uint64
		for _, d := range c.Docs {
			if d.Analysis.Profile == pr {
				docs++
				words += uint64(d.Analysis.WordCount)
			}
		}
		lr := format.LanguageRoot{Profile: pr, Documents: docs, TotalWords: words, Postings: root}
		if m.Schema == format.FieldManifestSchema {
			lr.Fields = c.FieldTrees.Roots[pr]
		}
		q, err := p.columnDirectory(c.QueryValues[pr])
		if err != nil {
			return err
		}
		r, err := p.columnDirectory(c.FragmentRefs[pr])
		if err != nil {
			return err
		}
		lr.QueryValues, lr.FragmentRefs = &q, &r
		stats, err := p.columnDirectory(c.QueryStats[pr])
		if err != nil {
			return err
		}
		lr.QueryStats = &stats
		if len(c.SortValues[pr]) > 0 {
			lr.SortValues = map[string]format.Descriptor{}
			for _, field := range sortedKeys(c.SortValues[pr]) {
				d, err := p.columnDirectory(c.SortValues[pr][field])
				if err != nil {
					return err
				}
				lr.SortValues[field] = d
			}
		}
		if fm := c.Filters[pr]; len(fm) > 0 {
			var es []format.DirEntry
			for _, b := range sortedKeys(fm) {
				es = append(es, fm[b])
				add(fm[b].Descriptor())
			}
			froot, err := p.directory(es)
			if err != nil {
				return err
			}
			lr.Filters = &froot
		}
		m.Languages = append(m.Languages, lr)
	}
	types, err := SortTypes(c.Docs)
	if err != nil {
		return err
	}
	if len(types) > 0 {
		m.Sorts = types
	}
	// Directories encoded this run are part of the candidate only when
	// reachable; collect them by walking from the roots.
	var walk func(d format.Descriptor) error
	walk = func(d format.Descriptor) error {
		if d == (format.Descriptor{}) {
			return nil
		}
		add(d)
		if d.Kind != format.KindDirectory && d.Kind != format.KindPostingsRoot {
			return nil
		}
		b, ok := p.encoded[d.Path()]
		if !ok {
			return nil // reused from the parent
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return err
		}
		switch record := r.(type) {
		case *format.Directory:
			for _, e := range record.Entries {
				if err := walk(e.Descriptor()); err != nil {
					return err
				}
			}
		case *format.PostingsRoot:
			return walk(record.Blocks.Descriptor())
		}
		return nil
	}
	if err := walk(m.Documents); err != nil {
		return err
	}
	for _, l := range m.Languages {
		for _, field := range l.Fields {
			if err := walk(field.Postings); err != nil {
				return err
			}
			if err := walk(field.QueryStats); err != nil {
				return err
			}
		}
		if err := walk(l.Postings); err != nil {
			return err
		}
		for _, d := range []format.Descriptor{*l.QueryValues, *l.FragmentRefs, *l.QueryStats} {
			if err := walk(d); err != nil {
				return err
			}
		}
		for _, d := range l.SortValues {
			if err := walk(d); err != nil {
				return err
			}
		}
		if l.Filters != nil {
			if err := walk(*l.Filters); err != nil {
				return err
			}
		}
	}
	if c.FieldTrees != nil && c.FieldTrees.Published {
		for path, size := range c.FieldTrees.Objects {
			inventory[path] = size
		}
	}
	if len(p.client) > 0 {
		m.Client = p.client
		for _, r := range p.client {
			inventory[r.Path] = r.Size
		}
	}
	if err := m.Validate(); err != nil {
		return err
	}
	mb, err := format.EncodeJSON(m)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(mb)
	digest := hex.EncodeToString(sum[:])
	ref := format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(mb))}
	h := format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref}
	if entry, ok := format.ClientEntryRef(p.client); ok {
		h.Client = &entry
	}
	head, err := format.EncodeJSON(h)
	if err != nil {
		return err
	}
	p.encoded[ref.Path] = mb
	inventory[ref.Path] = ref.Size

	var uploads []string
	for path := range inventory {
		if _, ok := p.parent.Inventory[path]; ok {
			p.plan.Reused = append(p.plan.Reused, path)
		} else if path != ref.Path {
			uploads = append(uploads, path)
		}
	}
	sort.Strings(uploads)
	sort.Strings(p.plan.Reused)
	uploads = append(uploads, ref.Path)
	for _, path := range uploads {
		b, ok := p.encoded[path]
		if !ok {
			return fmt.Errorf("build: %s is neither encoded nor in the parent inventory", path)
		}
		if err := p.sink.Put(path, b); err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		ct, cc := Metadata(path)
		p.plan.Uploads = append(p.plan.Uploads, Upload{Path: path, Size: uint32(len(b)), SHA256: hex.EncodeToString(sum[:]), ContentType: ct, CacheControl: cc})
		p.plan.Counters.ObjectsStaged++
		p.plan.Counters.BytesStaged += int64(len(b))
	}
	for path := range p.parent.Inventory {
		if _, ok := inventory[path]; !ok {
			p.plan.Obsolete = append(p.plan.Obsolete, path)
		}
	}
	sort.Strings(p.plan.Obsolete)
	c.Revision = m.Revision
	c.Manifest = ref
	c.Head = head
	c.Client = p.client
	c.Inventory = inventory
	p.plan.Revision = m.Revision
	p.plan.Manifest = ref
	p.plan.Head = head
	return nil
}

// Validation contains independently recomputed roots for comparison with a manifest.
type Validation struct {
	Documents                 format.Descriptor
	Postings, Filters         map[string]format.Descriptor
	QueryValues, FragmentRefs map[string]format.Descriptor
	QueryStats                map[string]format.Descriptor
	SortValues                map[string]map[string]format.Descriptor
	Fields                    map[string][]format.FieldRoot
	Counters                  Counters
}

// Check verifies that st's documents, fragments and document-values leaves
// agree, and recomputes the generation's roots from its leaf entries
// without staging anything. Publication compares the roots with the
// public manifest.
func Check(st *state.State) (docs format.Descriptor, postings, filters map[string]format.Descriptor, err error) {
	v, err := CheckWithColumns(st)
	return v.Documents, v.Postings, v.Filters, err
}

// CheckWithColumns derives columns once and reconstructs all postings/filters.
// It verifies the exact private inventory; validation CPU is corpus-wide.
// Callers must not modify st during validation. No result is cached in st.
func CheckWithColumns(st *state.State) (v Validation, err error) {
	defer func() {
		if err != nil {
			v = Validation{}
		}
	}()
	if err = st.Validate(); err != nil {
		return v, &Error{CodeInvalidState, err}
	}
	if _, err = SortTypes(st.Docs); err != nil {
		return v, err
	}
	p := validationPreparer(st)
	if v.QueryValues, v.FragmentRefs, v.SortValues, err = checkColumns(p, st); err != nil {
		return v, err
	}
	v.QueryStats = p.statsRoots
	if v.Documents, v.Postings, v.Filters, err = checkRoots(p, st); err != nil {
		return v, err
	}
	if st.FieldTrees != nil && st.FieldTrees.Published {
		var files map[string][]byte
		if files, err = CheckFieldTrees(st); err != nil {
			return v, err
		}
		v.Fields = map[string][]format.FieldRoot{}
		for profile, roots := range st.FieldTrees.Roots {
			v.Fields[profile] = append([]format.FieldRoot(nil), roots...)
		}
		for path, data := range files {
			p.encoded[path] = data
		}
		if err = checkFilters(p, st, func(string) bool { return true }); err != nil {
			return v, err
		}
	} else if err = checkPostings(st, func(string) bool { return true }, p); err != nil {
		return v, err
	}
	if err = p.checkExactInventory(); err != nil {
		return v, err
	}
	v.Counters = p.plan.Counters
	return v, nil
}

// validationPreparer shares read-only records and owns the maps derivation replaces.
func validationPreparer(st *state.State) *preparer {
	scratch := *st
	scratch.DocValues = make(map[uint32]format.DirEntry, len(st.DocValues))
	for b, e := range st.DocValues {
		scratch.DocValues[b] = e
	}
	return &preparer{cand: &scratch, plan: &Plan{}, encoded: map[string][]byte{}}
}

func checkRoots(p *preparer, st *state.State) (docs format.Descriptor, postings, filters map[string]format.Descriptor, err error) {
	bad := func(f string, args ...any) error { return &Error{CodeInvalidState, fmt.Errorf(f, args...)} }
	if st.QueryValues == nil {
		n := uint32(st.Options.DocsPerLeaf)
		buckets := map[uint32]bool{}
		for id, d := range st.Docs {
			u := &Upsert{SourceKey: d.SourceKey, URL: d.URL, Title: d.Title, Extraction: d.Extraction}
			if d.Fingerprint != Fingerprint(*u) {
				return docs, nil, nil, bad("document %d fingerprint", id)
			}
			_, frag, err := format.Encode(fragment(id, u))
			if err != nil || frag != d.Fragment {
				return docs, nil, nil, bad("document %d fragment does not match its record: %v", id, err)
			}
			buckets[id/n] = true
		}
		if len(buckets) != len(st.DocValues) {
			return docs, nil, nil, bad("%d document-values leaves for %d buckets", len(st.DocValues), len(buckets))
		}
		for b := range buckets {
			want, ok := st.DocValues[b]
			if !ok {
				return docs, nil, nil, bad("bucket %d has no document-values leaf", b)
			}
			if err := p.docValues(b); err != nil {
				return docs, nil, nil, err
			}
			if p.cand.DocValues[b] != want {
				return docs, nil, nil, bad("bucket %d leaf does not match its documents", b)
			}
		}
		var entries []format.DirEntry
		keys := make([]uint32, 0, len(st.DocValues))
		for b := range st.DocValues {
			keys = append(keys, b)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		for _, b := range keys {
			entries = append(entries, st.DocValues[b])
		}
		if docs, err = p.directory(entries); err != nil {
			return docs, nil, nil, err
		}
	}
	postings = map[string]format.Descriptor{}
	for pr, m := range st.Postings {
		var bounds []string
		for b := range m {
			bounds = append(bounds, b)
		}
		sort.Strings(bounds)
		var es []format.DirEntry
		for _, b := range bounds {
			es = append(es, m[b])
		}
		if postings[pr], err = p.directory(es); err != nil {
			return docs, nil, nil, err
		}
	}
	filters = map[string]format.Descriptor{}
	for pr, m := range st.Filters {
		if st.QueryValues == nil && len(st.Postings[pr]) == 0 {
			return docs, nil, nil, bad("profile %s has filters but no postings", pr)
		}
		var es []format.DirEntry
		for _, b := range sortedKeys(m) {
			es = append(es, m[b])
		}
		if filters[pr], err = p.directory(es); err != nil {
			return docs, nil, nil, err
		}
	}
	return docs, postings, filters, nil
}

// CheckPostings verifies st's postings leaves against its documents'
// analyses: a range has a leaf exactly when live keys fall in it, and each
// leaf whose path satisfies rebuilt is re-encoded from the analyses and
// must equal its entry. Leaves taken unchanged from a verified parent may
// be skipped only when their logical analyses are proven unchanged. Hot roots
// are always reconstructed with complete inventory checks. The caller and
// rebuilt callback must not mutate st during
// validation. Encoding uses private scratch and never modifies st.
func CheckPostings(st *state.State, rebuilt func(path string) bool) error {
	if err := st.Validate(); err != nil {
		return &Error{CodeInvalidState, fmt.Errorf("postings state: %v", err)}
	}
	p := validationPreparer(st)
	return checkPostings(st, rebuilt, p)
}

func checkPostings(st *state.State, rebuilt func(path string) bool, p *preparer) error {
	bad := func(f string, args ...any) error { return &Error{CodeInvalidState, fmt.Errorf(f, args...)} }
	profiles := map[string]bool{}
	p.plan.Counters.CorpusScans++
	p.plan.Counters.CorpusRecordsRead += len(st.Docs)
	for _, d := range st.Docs {
		profiles[d.Analysis.Profile] = true
	}
	for pr := range st.Postings {
		profiles[pr] = true
	}
	for pr := range profiles {
		p.plan.Counters.CorpusScans++
		p.plan.Counters.CorpusRecordsRead += len(st.Docs)
		members := map[string][]uint32{}
		for id, d := range st.Docs {
			if d.Analysis.Profile != pr {
				continue
			}
			seen := map[string]bool{}
			for _, t := range d.Analysis.Terms {
				if !seen[t.Key] {
					seen[t.Key] = true
					members[t.Key] = append(members[t.Key], id)
				}
			}
		}
		keys := make([]string, 0, len(members))
		for k := range members {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		bounds := st.Bounds[pr]
		if len(keys) > 0 && len(bounds) == 0 {
			return bad("profile %s has terms but no bounds", pr)
		}
		for i, b := range bounds {
			lo := sort.SearchStrings(keys, b)
			hi := len(keys)
			if i+1 < len(bounds) {
				hi = sort.SearchStrings(keys, bounds[i+1])
			}
			e, ok := st.Postings[pr][b]
			if ok != (hi > lo) {
				return bad("profile %s range %q: leaf present %v with %d keys", pr, b, ok, hi-lo)
			}
			if !ok {
				continue
			}
			if e.Low != keys[lo] || e.High != keys[hi-1] || (e.Kind == format.KindPostingsRoot && hi-lo != 1) {
				return bad("profile %s range %q lexical identity", pr, b)
			}
			if e.Kind != format.KindPostingsRoot && !rebuilt(e.Descriptor().Path()) {
				continue
			}
			want := map[string]bool{}
			docSet := map[uint32]bool{}
			for _, k := range keys[lo:hi] {
				want[k] = true
				for _, id := range members[k] {
					docSet[id] = true
				}
			}
			var docs []index.Analysed
			for id := range docSet {
				a := st.Docs[id].Analysis
				var terms []analysis.Term
				for _, t := range a.Terms {
					if want[t.Key] {
						terms = append(terms, t)
					}
				}
				a.Terms = terms
				docs = append(docs, index.Analysed{ID: id, Analysis: a})
			}
			terms, err := index.Postings(docs)
			if err != nil {
				return bad("profile %s range %q: %v", pr, b, err)
			}
			for _, document := range docs {
				if document.Analysis.Version != st.Analyser || document.Analysis.Profile != pr {
					return bad("profile %s range %q inconsistent analyser identity", pr, b)
				}
			}
			if e.Kind == format.KindPostingsRoot {
				if len(terms) != 1 {
					return bad("profile %s range %q wrapper has multiple logical keys", pr, b)
				}
				tree, err := index.AssemblePostings(st.Analyser, pr, terms[0], st.Options.LeafBytes, st.Options.DocsPerLeaf, st.Options.Fanout)
				if err != nil || tree.Root != e.Descriptor() {
					return bad("profile %s range %q wrapper differs from analysed postings: %v", pr, b, err)
				}
				p.plan.Counters.LeavesEncoded++
				for path, data := range tree.Files {
					p.encoded[path] = data
					if st.Inventory[path] != uint32(len(data)) {
						return bad("wrapper dependency %s absent or wrongly sized in inventory", path)
					}
				}
				continue
			}
			p.plan.Counters.LeavesEncoded++
			d, err := p.encode(&format.PostingsLeaf{Analyser: st.Analyser, Profile: pr, Terms: terms})
			if err != nil {
				return bad("profile %s range %q: %v", pr, b, err)
			}
			if entry(terms[0].Key, terms[len(terms)-1].Key, d) != e {
				return bad("profile %s range %q leaf does not match the analyses", pr, b)
			}
		}
	}
	if err := checkFilters(p, st, rebuilt); err != nil {
		return err
	}
	return p.checkEncodedInventory()
}

// checkFilters verifies filter leaves against the documents' fields like
// CheckPostings.
func checkFilters(p *preparer, st *state.State, rebuilt func(path string) bool) error {
	bad := func(f string, args ...any) error { return &Error{CodeInvalidState, fmt.Errorf(f, args...)} }
	profiles := map[string]bool{}
	p.plan.Counters.CorpusScans++
	p.plan.Counters.CorpusRecordsRead += len(st.Docs)
	for _, d := range st.Docs {
		profiles[d.Analysis.Profile] = true
	}
	for pr := range st.Filters {
		profiles[pr] = true
	}
	for pr := range profiles {
		p.plan.Counters.CorpusScans++
		p.plan.Counters.CorpusRecordsRead += len(st.Docs)
		members := filterMembers(st, pr)
		keys := sortedKeys(members)
		bounds := st.FilterBounds[pr]
		if len(keys) == 0 {
			if len(bounds) > 0 || len(st.Filters[pr]) > 0 {
				return bad("profile %s has a filter tree but no filter memberships", pr)
			}
			continue
		}
		if len(bounds) == 0 {
			return bad("profile %s has filter memberships but no filter bounds", pr)
		}
		for i, b := range bounds {
			lo, hi := sort.SearchStrings(keys, b), len(keys)
			if i+1 < len(bounds) {
				hi = sort.SearchStrings(keys, bounds[i+1])
			}
			e, ok := st.Filters[pr][b]
			if ok != (hi > lo) {
				return bad("profile %s filter range %q: leaf present %v with %d keys", pr, b, ok, hi-lo)
			}
			if !ok || !rebuilt(e.Descriptor().Path()) {
				continue
			}
			ms := memberships(keys[lo:hi], members)
			p.plan.Counters.LeavesEncoded++
			d, err := p.encode(&format.FilterLeaf{Memberships: ms})
			if err != nil {
				return bad("profile %s filter range %q: %v", pr, b, err)
			}
			if entry(ms[0].Key(), ms[len(ms)-1].Key(), d) != e {
				return bad("profile %s filter range %q leaf does not match the documents", pr, b)
			}
		}
	}
	return nil
}
