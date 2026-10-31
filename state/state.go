// Package state holds Tsuri's private incremental state and its store.
package state

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/dirlock"
)

// Schema names the state layout.
const Schema = "tsuri-state-v1"

// HotPostingsLayout names the private, publication-gated wrapper layout.
const HotPostingsLayout = "tsuri-hot-postings-v1"

// Options are the persisted partition options.
type Options struct {
	PostingsLayout string `json:"postings_layout,omitempty"`
	LeafBytes      int    `json:"leaf_bytes"`
	DocsPerLeaf    int    `json:"docs_per_leaf"`
	Fanout         int    `json:"fanout"`
}

// Doc is one live document.
type Doc struct {
	ID          uint32              `json:"id"`
	SourceKey   string              `json:"source_key"`
	URL         string              `json:"url"`
	Title       string              `json:"title"`
	Fingerprint string              `json:"fingerprint"`
	Extraction  analysis.Extraction `json:"extraction"`
	Analysis    analysis.Analysis   `json:"analysis"`
	Fragment    format.Descriptor   `json:"fragment"`
}

// Leaf is a current leaf entry: postings for a range or document values
// for a bucket.
type Leaf struct {
	Bound string          `json:"bound"`
	Entry format.DirEntry `json:"entry"`
}

// State is a complete private snapshot.
type State struct {
	Schema    string  `json:"schema"`
	Analyser  string  `json:"analyser"`
	Lineage   string  `json:"lineage"`
	Revision  uint64  `json:"revision"`
	Options   Options `json:"options"`
	NextID    uint32  `json:"next_id"`
	Exhausted bool    `json:"exhausted,omitempty"`
	// IDs maps every source key ever seen to its ID.
	IDs  map[string]uint32 `json:"ids"`
	Docs map[uint32]*Doc   `json:"docs"`
	// Bounds lists each profile's postings range lower bounds.
	Bounds map[string][]string `json:"bounds"`
	// Postings maps profile and range bound to the range's leaf.
	Postings map[string]map[string]format.DirEntry `json:"postings"`
	// DocValues maps bucket number to its leaf.
	DocValues map[uint32]format.DirEntry `json:"doc_values"`
	// QueryValues and FragmentRefs map profile and fixed ID bucket to leaves.
	// They are absent in retained v1 snapshots.
	QueryStats   map[string]map[uint32]format.DirEntry `json:"query_stats,omitempty"`
	QueryValues  map[string]map[uint32]format.DirEntry `json:"query_values,omitempty"`
	FragmentRefs map[string]map[uint32]format.DirEntry `json:"fragment_refs,omitempty"`
	// SortValues maps profile, field and fixed ID bucket to sparse leaves.
	SortValues map[string]map[string]map[uint32]format.DirEntry `json:"sort_values,omitempty"`
	// FilterBounds lists each profile's filter range lower bounds and
	// Filters maps each profile's lower bound to its filter leaf.
	FilterBounds map[string][]string                   `json:"filter_bounds,omitempty"`
	Filters      map[string]map[string]format.DirEntry `json:"filters,omitempty"`
	// Inventory maps every path of the current generation to its size.
	Inventory map[string]uint32 `json:"inventory"`
	Head      []byte            `json:"head,omitempty"`
	Manifest  format.FileRef    `json:"manifest"`
	// Client lists the published browser client assets (TSURI-012.3).
	Client     []format.FileRef `json:"client,omitempty"`
	FieldTrees *FieldTrees      `json:"field_trees,omitempty"`
}

// New returns an empty state for a new lineage.
func New(lineage string, opt Options) *State {
	return &State{
		Schema: Schema, Analyser: analysis.AnalyserVersion, Lineage: lineage, Options: opt,
		IDs: map[string]uint32{}, Docs: map[uint32]*Doc{}, Bounds: map[string][]string{},
		Postings: map[string]map[string]format.DirEntry{}, DocValues: map[uint32]format.DirEntry{},
		Inventory: map[string]uint32{},
	}
}

// Clone returns a deep copy.
func (s *State) Clone() *State {
	return cloneValue(reflect.ValueOf(s)).Interface().(*State)
}

// cloneValue copies in-memory state without persistence buffers. Immutable
// scalar fields, including unexported codec markers, are copied as values.
func cloneValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(cloneValue(v.Elem()))
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), cloneValue(iter.Value()))
		}
		return out
	case reflect.Slice:
		if v.IsNil() {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		if v.Type().Elem().Kind() == reflect.Uint8 || v.Type().Elem() == reflect.TypeFor[analysis.Term]() || v.Type().Elem() == reflect.TypeFor[analysis.Token]() || v.Type().Elem() == reflect.TypeFor[analysis.Anchor]() {
			reflect.Copy(out, v)
			return out
		}
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(cloneValue(v.Index(i)))
		}
		return out
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				out.Field(i).Set(cloneValue(v.Field(i)))
			}
		}
		return out
	default:
		return v
	}
}

// Option limits.
const (
	MaxLeafBytes   = format.MaxDecodedSize
	MaxDocsPerLeaf = 1 << 16
	MaxFanout      = 4096
)

// Validate checks the structural invariants of a state.
func (s *State) Validate() error {
	if s.Schema != Schema {
		return fail(CodeCorrupt, "schema %q", s.Schema)
	}
	if s.Analyser != analysis.AnalyserVersion {
		return fail(CodeCorrupt, "analyser %s, need a full rebuild into a new lineage for %s", s.Analyser, analysis.AnalyserVersion)
	}
	if s.Lineage == "" {
		return fail(CodeCorrupt, "empty lineage")
	}
	if s.IDs == nil || s.Docs == nil || s.Bounds == nil || s.Postings == nil || s.DocValues == nil || s.Inventory == nil {
		return fail(CodeCorrupt, "missing maps")
	}
	if err := validateFieldTrees(s.FieldTrees); err != nil {
		return err
	}
	o := s.Options
	if o.PostingsLayout != "" && o.PostingsLayout != HotPostingsLayout {
		return fail(CodeCorrupt, "unsupported postings layout %q", o.PostingsLayout)
	}
	if o.LeafBytes < 1 || o.LeafBytes > MaxLeafBytes || o.DocsPerLeaf < 1 || o.DocsPerLeaf > MaxDocsPerLeaf || o.Fanout < 2 || o.Fanout > MaxFanout {
		return fail(CodeCorrupt, "options %+v outside leaf bytes 1..%d, documents per leaf 1..%d, fanout 2..%d", o, MaxLeafBytes, MaxDocsPerLeaf, MaxFanout)
	}
	if (s.Revision == 0) != (s.Manifest == format.FileRef{}) || (s.Revision == 0) != (len(s.Head) == 0) {
		return fail(CodeCorrupt, "revision %d is inconsistent with its manifest and head", s.Revision)
	}
	if s.Revision == 0 && (len(s.Docs) > 0 || len(s.Inventory) > 0 || len(s.Postings) > 0 || len(s.DocValues) > 0) {
		return fail(CodeCorrupt, "an unpublished state holds a generation")
	}
	if s.Revision > 0 && len(s.Docs) == 0 {
		return fail(CodeCorrupt, "revision %d has no live documents", s.Revision)
	}
	ids := map[uint32]string{}
	for k, id := range s.IDs {
		if k == "" || (!s.Exhausted && id >= s.NextID) {
			return fail(CodeCorrupt, "source key %q has ID %d at next ID %d", k, id, s.NextID)
		}
		if other, dup := ids[id]; dup {
			return fail(CodeCorrupt, "source keys %q and %q share ID %d", other, k, id)
		}
		ids[id] = k
	}
	if s.Exhausted && s.NextID != math.MaxUint32 {
		return fail(CodeCorrupt, "IDs exhausted at next ID %d", s.NextID)
	}
	urls := map[string]bool{}
	for id, d := range s.Docs {
		if d == nil {
			return fail(CodeCorrupt, "document %d is nil", id)
		}
		if reg, ok := s.IDs[d.SourceKey]; !ok || reg != id || d.ID != id || d.SourceKey == "" || d.URL == "" {
			return fail(CodeCorrupt, "document %d is inconsistent with the registry", id)
		}
		if urls[d.URL] {
			return fail(CodeCorrupt, "URL %q is live twice", d.URL)
		}
		urls[d.URL] = true
	}
	if err := s.checkColumns(); err != nil {
		return err
	}
	if err := checkTree("postings", s.Bounds, s.Postings); err != nil {
		return err
	}
	for profile, leaves := range s.Postings {
		bounds := s.Bounds[profile]
		for bound, entry := range leaves {
			if entry.Kind != format.KindPostings && (entry.Kind != format.KindPostingsRoot || o.PostingsLayout != HotPostingsLayout) {
				return fail(CodeCorrupt, "profile %s unsupported postings kind %d", profile, entry.Kind)
			}
			if err := (&format.Directory{Entries: []format.DirEntry{entry}}).Validate(); err != nil {
				return fail(CodeCorrupt, "profile %s postings descriptor: %v", profile, err)
			}
			i := sort.SearchStrings(bounds, bound)
			if entry.Low < bound || (i+1 < len(bounds) && entry.High >= bounds[i+1]) {
				return fail(CodeCorrupt, "profile %s postings outside lexical range", profile)
			}
			if entry.Kind == format.KindPostingsRoot && entry.Low != entry.High {
				return fail(CodeCorrupt, "profile %s wrapper spans multiple keys", profile)
			}
			if s.Inventory[entry.Descriptor().Path()] != entry.StoredSize {
				return fail(CodeCorrupt, "profile %s postings absent from inventory", profile)
			}
		}
	}
	if len(s.Client) > 0 {
		if err := format.CheckClient(s.Client); err != nil {
			return fail(CodeCorrupt, "client: %v", err)
		}
		for _, r := range s.Client {
			if size, ok := s.Inventory[r.Path]; !ok || size != r.Size {
				return fail(CodeCorrupt, "client asset %s is not in the inventory", r.Path)
			}
		}
	}
	if len(s.Head) > 0 {
		h, err := format.DecodeHead(s.Head)
		if err != nil {
			return fail(CodeCorrupt, "head: %v", err)
		}
		if h.Manifest != s.Manifest {
			return fail(CodeCorrupt, "head names manifest %s, state %s", h.Manifest.Path, s.Manifest.Path)
		}
		if err := format.CheckHeadClient(h, &format.Manifest{Client: s.Client}); err != nil {
			return fail(CodeCorrupt, "head: %v", err)
		}
	}
	return checkTree("filters", s.FilterBounds, s.Filters)
}

// checkTree checks that each profile's bounds start with the empty key and
// ascend strictly, and that every leaf sits at a bound.
func checkTree(what string, bounds map[string][]string, leaves map[string]map[string]format.DirEntry) error {
	for pr, bs := range bounds {
		if len(bs) == 0 || bs[0] != "" {
			return fail(CodeCorrupt, "profile %s %s bounds do not start with the empty key", pr, what)
		}
		for i := 1; i < len(bs); i++ {
			if bs[i] <= bs[i-1] {
				return fail(CodeCorrupt, "profile %s %s bounds are not strictly ascending", pr, what)
			}
		}
	}
	for pr, m := range leaves {
		bs, ok := bounds[pr]
		if !ok {
			return fail(CodeCorrupt, "profile %s has %s but no bounds", pr, what)
		}
		for b := range m {
			if i := sort.SearchStrings(bs, b); i == len(bs) || bs[i] != b {
				return fail(CodeCorrupt, "profile %s %s at %q is not a bound", pr, what, b)
			}
		}
	}
	return nil
}

// Range returns the lower bound of the range containing key.
func (s *State) Range(profile, key string) string { return rangeOf(s.Bounds[profile], key) }

// FilterRange returns the lower bound of the filter range containing key.
func (s *State) FilterRange(profile, key string) string {
	return rangeOf(s.FilterBounds[profile], key)
}

func rangeOf(b []string, key string) string {
	i := sort.Search(len(b), func(i int) bool { return b[i] > key })
	return b[i-1]
}

// Codes of state failures.
const (
	CodeCorrupt        format.Code = "corrupt_state"
	CodeInvalidReceipt format.Code = "invalid_receipt"
	CodeBlocked        format.Code = "blocked"
)

// Error is a state or publication failure with a code.
type Error struct {
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri state: %s: %v", e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a state error, or "".
func CodeOf(err error) format.Code {
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func fail(code format.Code, msg string, args ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(msg, args...)}
}

// Size limits for stored state and journals.
const (
	MaxStoredState  = 256 << 20
	MaxDecodedState = 1 << 30
	MaxJournal      = 64 << 10
)

// readLimited reads at most limit bytes and fails beyond that.
func readLimited(r io.Reader, limit int64, what string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fail(CodeCorrupt, "%s: %v", what, err)
	}
	if int64(len(b)) > limit {
		return nil, fail(CodeCorrupt, "%s exceeds %d bytes", what, limit)
	}
	return b, nil
}

// Marshal writes state as gzip JSON. Gzip headers carry no time or name.
func Marshal(s *State) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := jsonv2.MarshalWrite(zw, s, json.DefaultOptionsV1()); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Unmarshal reads and checks state.
func Unmarshal(b []byte) (*State, error) {
	s, err := decode(b)
	if err != nil {
		return nil, err
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func decode(b []byte) (*State, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fail(CodeCorrupt, "gzip: %v", err)
	}
	defer zr.Close()
	j, err := readLimited(zr, MaxDecodedState, "decoded state")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return nil, fail(CodeCorrupt, "json: %v", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fail(CodeCorrupt, "json: trailing data")
	}
	return &s, nil
}

// Journal phases.
const (
	PhasePrepared        = "prepared"
	PhaseObjectsVerified = "objects-verified"
	PhaseSwapPending     = "head-swap-pending"
	PhaseHeadVisible     = "head-visible-unverified"
	PhaseVerified        = "verified"
	PhaseConflict        = "conflict"
)

// Journal records an in-flight publication.
type Journal struct {
	Phase     string         `json:"phase"`
	Lineage   string         `json:"lineage"`
	Revision  uint64         `json:"revision"`
	Parent    format.FileRef `json:"parent"`
	ParentTag string         `json:"parent_etag"`
	Candidate format.FileRef `json:"candidate"`
	CandTag   string         `json:"candidate_etag"`
	Note      string         `json:"note,omitempty"`
	// VerifiedAt is set when the phase becomes verified (TSURI-008.4).
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
}

// Blocking reports whether the journal blocks new publication.
func (j *Journal) Blocking() bool {
	return j != nil && (j.Phase == PhaseSwapPending || j.Phase == PhaseHeadVisible || j.Phase == PhaseConflict || j.Phase == PhaseVerified)
}

func isTag(t string) bool {
	if len(t) != 64 {
		return false
	}
	for _, c := range t {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// Validate checks a journal's structure.
func (j *Journal) Validate() error {
	switch j.Phase {
	case PhasePrepared, PhaseObjectsVerified, PhaseSwapPending, PhaseHeadVisible, PhaseVerified, PhaseConflict:
	default:
		return fail(CodeCorrupt, "journal phase %q", j.Phase)
	}
	if j.Lineage == "" || j.Revision == 0 {
		return fail(CodeCorrupt, "journal without lineage or revision")
	}
	if j.Candidate.Path == "" || !isTag(j.Candidate.Digest) || j.Candidate.Size == 0 || !isTag(j.CandTag) {
		return fail(CodeCorrupt, "journal without a candidate manifest and head tag")
	}
	if (j.Parent == format.FileRef{}) != (j.ParentTag == "") || (j.ParentTag != "" && !isTag(j.ParentTag)) {
		return fail(CodeCorrupt, "journal parent and parent tag disagree")
	}
	if (j.Parent == format.FileRef{}) != (j.Revision == 1) {
		return fail(CodeCorrupt, "journal revision %d is inconsistent with its parent", j.Revision)
	}
	if j.Parent == j.Candidate || j.ParentTag == j.CandTag {
		return fail(CodeCorrupt, "journal parent equals its candidate")
	}
	if (j.Phase == PhaseVerified) != (j.VerifiedAt != nil) {
		return fail(CodeCorrupt, "journal phase %s and verification time disagree", j.Phase)
	}
	return nil
}

// Receipt is the outcome of a publication.
type Receipt struct {
	Lineage   string         `json:"lineage"`
	Revision  uint64         `json:"revision"`
	Parent    format.FileRef `json:"parent"`
	Candidate format.FileRef `json:"candidate"`
	Verified  bool           `json:"verified"`
	DryRun    bool           `json:"dry_run"`
	// VerifiedAt is the journal's verification time.
	VerifiedAt time.Time `json:"verified_at"`
}

// DirStore keeps state files in a private directory.
type DirStore struct{ Dir string }

func (d DirStore) path(name string) string { return filepath.Join(d.Dir, name) }

// Lock holds the store's exclusive lock, shared within the process and,
// on Unix, across processes, until the returned function is called.
func (d DirStore) Lock() (func(), error) { return dirlock.Lock(d.Dir) }

func (d DirStore) write(name string, b []byte) error {
	if err := dirlock.MkdirAll(d.Dir, 0o700); err != nil {
		return err
	}
	tmp := d.path("." + name + ".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.path(name)); err != nil {
		return err
	}
	return dirlock.SyncDir(d.Dir)
}

func (d DirStore) load(name string) (*State, error) {
	f, err := os.Open(d.path(name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readLimited(f, MaxStoredState, name)
	if err != nil {
		return nil, err
	}
	return Unmarshal(b)
}

// Published returns the published state, or ok false when none exists.
func (d DirStore) Published() (s *State, ok bool, err error) {
	s, err = d.load("published.json.gz")
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return s, err == nil, err
}

// Candidate returns the stored candidate state.
func (d DirStore) Candidate() (*State, error) { return d.load("candidate.json.gz") }

// SaveCandidate stores a candidate state.
func (d DirStore) SaveCandidate(s *State) error {
	b, err := Marshal(s)
	if err != nil {
		return err
	}
	return d.write("candidate.json.gz", b)
}

// Journal returns the current journal, or nil.
func (d DirStore) Journal() (*Journal, error) {
	f, err := os.Open(d.path("journal.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readLimited(f, MaxJournal, "journal")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var j Journal
	if err := dec.Decode(&j); err != nil {
		return nil, fail(CodeCorrupt, "journal: %v", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fail(CodeCorrupt, "journal: trailing data")
	}
	if err := j.Validate(); err != nil {
		return nil, err
	}
	return &j, nil
}

// SaveJournal durably records j.
func (d DirStore) SaveJournal(j *Journal) error {
	if err := j.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return d.write("journal.json", append(b, '\n'))
}

// ClearJournal removes the journal.
func (d DirStore) ClearJournal() error {
	if err := os.Remove(d.path("journal.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return dirlock.SyncDir(d.Dir)
}

// HeadTag returns the tag of head bytes as the publisher computes it.
func HeadTag(head []byte) string {
	if head == nil {
		return ""
	}
	sum := sha256.Sum256(head)
	return hex.EncodeToString(sum[:])
}

// Settle finishes a promotion interrupted after the candidate was renamed
// to published but before the journal was removed. It reports whether it
// did so. A verified journal whose candidate is missing and whose
// generation is not the published one is corrupt.
func (d DirStore) Settle() (bool, error) {
	j, err := d.Journal()
	if err != nil || j == nil || j.Phase != PhaseVerified {
		return false, err
	}
	if _, err := os.Stat(d.path("candidate.json.gz")); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	p, ok, err := d.Published()
	if err != nil {
		return false, err
	}
	if !ok || p.Manifest != j.Candidate || p.Lineage != j.Lineage || p.Revision != j.Revision || HeadTag(p.Head) != j.CandTag {
		return false, fail(CodeCorrupt, "verified journal for revision %d has no candidate and is not the published generation", j.Revision)
	}
	return true, d.ClearJournal()
}

// CheckNotBlocked fails when the journal blocks new work.
func (d DirStore) CheckNotBlocked() error {
	unlock, err := d.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := d.Settle(); err != nil {
		return err
	}
	j, err := d.Journal()
	if err != nil {
		return err
	}
	if j.Blocking() {
		return fail(CodeBlocked, "publication of revision %d (%s) is %s; recover, roll back or reconcile first", j.Revision, j.Candidate.Digest, j.Phase)
	}
	return nil
}

// Commit promotes the stored candidate for a verified receipt. The
// journal must be verified for the same publication. Commit is
// idempotent: retrying it after an interrupted promotion finishes it.
func (d DirStore) Commit(r Receipt) error {
	if r.DryRun || !r.Verified {
		return fail(CodeInvalidReceipt, "receipt is dry-run or unverified")
	}
	unlock, err := d.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	same := func(lineage string, revision uint64, cand format.FileRef) bool {
		return lineage == r.Lineage && revision == r.Revision && cand == r.Candidate
	}
	if _, err := d.Settle(); err != nil {
		return err
	}
	j, err := d.Journal()
	if err != nil {
		return err
	}
	p, ok, err := d.Published()
	if err != nil {
		return err
	}
	if j == nil {
		if ok && same(p.Lineage, p.Revision, p.Manifest) {
			return nil // already committed
		}
		return fail(CodeInvalidReceipt, "no publication in progress")
	}
	if j.Phase != PhaseVerified || !same(j.Lineage, j.Revision, j.Candidate) || j.Parent != r.Parent {
		return fail(CodeInvalidReceipt, "receipt for revision %d does not match the %s journal for revision %d", r.Revision, j.Phase, j.Revision)
	}
	c, err := d.Candidate()
	if err != nil {
		return fail(CodeInvalidReceipt, "no candidate: %v", err)
	}
	if !same(c.Lineage, c.Revision, c.Manifest) || HeadTag(c.Head) != j.CandTag {
		return fail(CodeInvalidReceipt, "receipt for %s revision %d does not match candidate %s revision %d", r.Candidate.Digest, r.Revision, c.Manifest.Digest, c.Revision)
	}
	var parent format.FileRef
	if ok {
		parent = p.Manifest
		if p.Lineage != c.Lineage || p.Revision == math.MaxUint64 || c.Revision != p.Revision+1 {
			return fail(CodeInvalidReceipt, "candidate %s revision %d does not follow published %s revision %d", c.Lineage, c.Revision, p.Lineage, p.Revision)
		}
	} else if c.Revision != 1 {
		return fail(CodeInvalidReceipt, "a first publication has revision %d", c.Revision)
	}
	if parent != r.Parent {
		return fail(CodeInvalidReceipt, "receipt parent %s is not the published %s", r.Parent.Digest, parent.Digest)
	}
	h, err := d.History()
	if err != nil {
		return err
	}
	var pub *State
	if ok {
		pub = p
	}
	if changed, err := h.record(pub, c, *j.VerifiedAt); err != nil {
		return err
	} else if changed {
		if err := d.SaveHistory(h); err != nil {
			return err
		}
	}
	if err := os.Rename(d.path("candidate.json.gz"), d.path("published.json.gz")); err != nil {
		return err
	}
	if err := dirlock.SyncDir(d.Dir); err != nil {
		return err
	}
	return d.ClearJournal()
}
