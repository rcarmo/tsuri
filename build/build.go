// Package build applies explicit changes to private state and stages the
// objects of a candidate generation without remote I/O.
package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"fmt"

	"sort"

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
	DocumentsAnalysed  int   `json:"documents_analysed"`
	DocumentsSkipped   int   `json:"documents_skipped"`
	RecordsRead        int   `json:"records_read"`
	LeavesEncoded      int   `json:"leaves_encoded"`
	DirectoriesEncoded int   `json:"directories_encoded"`
	ObjectsStaged      int   `json:"objects_staged"`
	BytesStaged        int64 `json:"bytes_staged"`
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
func (m MemorySink) Put(p string, b []byte) error {
	return notImplemented{}
}

// Get implements ObjectSource.
func (m MemorySink) Get(p string) ([]byte, error) {
	return *new([]byte), notImplemented{}
}

// DirSink stages bytes under a private directory.
type DirSink string

// Put implements ObjectSink.
func (d DirSink) Put(p string, b []byte) error {
	return notImplemented{}
}

// Get implements ObjectSource.
func (d DirSink) Get(p string) ([]byte, error) {
	return *new([]byte), notImplemented{}
}

// Metadata returns a public file's content type and cache policy.
func Metadata(p string) (contentType, cacheControl string) {
	panic("not implemented")
}

// Fingerprint returns a record's search fingerprint.
func Fingerprint(u Upsert) string {
	panic("not implemented")
}

// Defaults fills zero options.
func Defaults(o state.Options) state.Options {
	panic("not implemented")
}

type preparer struct {
	cand    *state.State
	parent  *state.State
	sink    ObjectSink
	plan    *Plan
	encoded map[string][]byte
}

// PrepareStore loads the published state from store, or starts lineage
// when none exists, and prepares changes. It fails when the store's
// journal blocks publication.
func PrepareStore(ctx context.Context, store state.DirStore, lineage string, opt state.Options, changes []Change, sink ObjectSink) (*Plan, error) {
	return *new(*Plan), notImplemented{}
}

// Prepare applies changes to a copy of st and stages new objects in sink.
// It does not modify st.
func Prepare(ctx context.Context, st *state.State, changes []Change, sink ObjectSink) (*Plan, error) {
	return *new(*Plan), notImplemented{}
}

// Allocate IDs for new live keys in ascending key order.

func fragment(id uint32, u *Upsert) *format.Fragment {
	f := &format.Fragment{DocID: id, URL: u.URL, Title: u.Title, Text: u.Extraction.DisplayText}
	for _, t := range u.Extraction.Tokens {
		f.Spans = append(f.Spans, format.Span{Start: t.Start, End: t.End})
	}
	for _, an := range u.Extraction.Anchors {
		f.Anchors = append(f.Anchors, format.FragmentAnchor{ID: an.ID, Element: an.Element, Text: an.Text, Start: an.StartPosition, End: an.EndPosition})
	}
	return f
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
	for i, t := range terms {
		n, err := format.PayloadSize(t)
		if err != nil {
			return err
		}
		sizes[i] = n
		total += n
	}
	if total > p.cand.Options.LeafBytes && len(terms) > 1 {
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
				Fragment: d.Fragment.Digest, FragStored: d.Fragment.StoredSize, FragSize: d.Fragment.DecodedSize})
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

func (p *preparer) manifest() error {
	c := p.cand
	m := &format.Manifest{
		Schema: format.ManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor},
		Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: c.Lineage, Revision: c.Revision + 1,
	}
	inventory := map[string]uint32{}
	add := func(d format.Descriptor) { inventory[d.Path()] = d.StoredSize }

	var buckets []uint32
	for b := range c.DocValues {
		buckets = append(buckets, b)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })
	var docEntries []format.DirEntry
	for _, b := range buckets {
		docEntries = append(docEntries, c.DocValues[b])
		add(c.DocValues[b].Descriptor())
	}
	var err error
	if m.Documents, err = p.directory(docEntries); err != nil {
		return err
	}
	for _, d := range c.Docs {
		add(d.Fragment)
	}
	var profiles []string
	for pr := range c.Postings {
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
			entries = append(entries, c.Postings[pr][b])
			add(c.Postings[pr][b].Descriptor())
		}
		root, err := p.directory(entries)
		if err != nil {
			return err
		}
		var docs uint32
		var words uint64
		for _, d := range c.Docs {
			if d.Analysis.Profile == pr {
				docs++
				words += uint64(d.Analysis.WordCount)
			}
		}
		m.Languages = append(m.Languages, format.LanguageRoot{Profile: pr, Documents: docs, TotalWords: words, Postings: root})
	}
	// Directories encoded this run are part of the candidate only when
	// reachable; collect them by walking from the roots.
	var walk func(d format.Descriptor) error
	walk = func(d format.Descriptor) error {
		add(d)
		b, ok := p.encoded[d.Path()]
		if !ok {
			return nil // reused from the parent
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return err
		}
		for _, e := range r.(*format.Directory).Entries {
			if e.Kind == format.KindDirectory {
				if err := walk(e.Descriptor()); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(m.Documents); err != nil {
		return err
	}
	for _, l := range m.Languages {
		if err := walk(l.Postings); err != nil {
			return err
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
	head, err := format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref})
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
	c.Inventory = inventory
	p.plan.Revision = m.Revision
	p.plan.Manifest = ref
	p.plan.Head = head
	return nil
}

type notImplemented struct{}

func (notImplemented) Error() string { return "not implemented" }
