// Package state holds Tsuri's private incremental state and its store.
package state

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// Schema names the state layout.
const Schema = "tsuri-state-v1"

// Options are the persisted partition options.
type Options struct {
	LeafBytes   int `json:"leaf_bytes"`
	DocsPerLeaf int `json:"docs_per_leaf"`
	Fanout      int `json:"fanout"`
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
	// Inventory maps every path of the current generation to its size.
	Inventory map[string]uint32 `json:"inventory"`
	Head      []byte            `json:"head,omitempty"`
	Manifest  format.FileRef    `json:"manifest"`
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
	b, err := Marshal(s)
	if err != nil {
		panic(err)
	}
	c, err := Unmarshal(b)
	if err != nil {
		panic(err)
	}
	return c
}

// Range returns the lower bound of the range containing key.
func (s *State) Range(profile, key string) string {
	b := s.Bounds[profile]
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

// Marshal writes state as gzip JSON. Gzip headers carry no time or name.
func Marshal(s *State) ([]byte, error) {
	j, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(j); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Unmarshal reads and checks state.
func Unmarshal(b []byte) (*State, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fail(CodeCorrupt, "gzip: %v", err)
	}
	j, err := io.ReadAll(zr)
	if err != nil {
		return nil, fail(CodeCorrupt, "gzip: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return nil, fail(CodeCorrupt, "json: %v", err)
	}
	if s.Schema != Schema {
		return nil, fail(CodeCorrupt, "schema %q", s.Schema)
	}
	if s.Analyser != analysis.AnalyserVersion {
		return nil, fail(CodeCorrupt, "analyser %s, need a full rebuild into a new lineage for %s", s.Analyser, analysis.AnalyserVersion)
	}
	if s.IDs == nil || s.Docs == nil || s.Bounds == nil || s.Postings == nil || s.DocValues == nil || s.Inventory == nil {
		return nil, fail(CodeCorrupt, "missing maps")
	}
	for id, d := range s.Docs {
		if d == nil || d.ID != id || s.IDs[d.SourceKey] != id {
			return nil, fail(CodeCorrupt, "document %d is inconsistent with the registry", id)
		}
	}
	return &s, nil
}

// Journal phases.
const (
	PhasePrepared        = "prepared"
	PhaseObjectsVerified = "objects-verified"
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
}

// Blocking reports whether the journal blocks new publication.
func (j *Journal) Blocking() bool {
	return j != nil && (j.Phase == PhaseHeadVisible || j.Phase == PhaseConflict || j.Phase == PhaseVerified)
}

// Receipt is the outcome of a publication.
type Receipt struct {
	Lineage   string         `json:"lineage"`
	Revision  uint64         `json:"revision"`
	Parent    format.FileRef `json:"parent"`
	Candidate format.FileRef `json:"candidate"`
	Verified  bool           `json:"verified"`
	DryRun    bool           `json:"dry_run"`
}

// DirStore keeps state files in a private directory.
type DirStore struct{ Dir string }

func (d DirStore) path(name string) string { return filepath.Join(d.Dir, name) }

func (d DirStore) write(name string, b []byte) error {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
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
	return os.Rename(tmp, d.path(name))
}

func (d DirStore) load(name string) (*State, error) {
	b, err := os.ReadFile(d.path(name))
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
	b, err := os.ReadFile(d.path("journal.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, fail(CodeCorrupt, "journal: %v", err)
	}
	return &j, nil
}

// SaveJournal durably records j.
func (d DirStore) SaveJournal(j *Journal) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return d.write("journal.json", append(b, '\n'))
}

// ClearJournal removes the journal.
func (d DirStore) ClearJournal() error {
	if err := os.Remove(d.path("journal.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// CheckNotBlocked fails when the journal blocks new work.
func (d DirStore) CheckNotBlocked() error {
	j, err := d.Journal()
	if err != nil {
		return err
	}
	if j.Blocking() {
		return fail(CodeBlocked, "publication of revision %d (%s) is %s; recover, roll back or reconcile first", j.Revision, j.Candidate.Digest, j.Phase)
	}
	return nil
}

// Commit promotes the stored candidate for a verified receipt.
func (d DirStore) Commit(r Receipt) error {
	if r.DryRun || !r.Verified {
		return fail(CodeInvalidReceipt, "receipt is dry-run or unverified")
	}
	c, err := d.Candidate()
	if err != nil {
		return fail(CodeInvalidReceipt, "no candidate: %v", err)
	}
	if c.Manifest != r.Candidate || c.Lineage != r.Lineage || c.Revision != r.Revision {
		return fail(CodeInvalidReceipt, "receipt for %s revision %d does not match candidate %s revision %d", r.Candidate.Digest, r.Revision, c.Manifest.Digest, c.Revision)
	}
	p, ok, err := d.Published()
	if err != nil {
		return err
	}
	var parent format.FileRef
	if ok {
		parent = p.Manifest
	}
	if parent != r.Parent {
		return fail(CodeInvalidReceipt, "receipt parent %s is not the published %s", r.Parent.Digest, parent.Digest)
	}
	if err := os.Rename(d.path("candidate.json.gz"), d.path("published.json.gz")); err != nil {
		return err
	}
	if err := os.Remove(d.path("journal.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
