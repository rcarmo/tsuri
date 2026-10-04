// Package state holds Tsuri's private incremental state and its store.
package state

import (
	"fmt"

	"os"
	"path/filepath"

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
	panic("not implemented")
}

// Clone returns a deep copy.
func (s *State) Clone() *State {
	panic("not implemented")
}

// Range returns the lower bound of the range containing key.
func (s *State) Range(profile, key string) string {
	panic("not implemented")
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
	panic("not implemented")
}

func fail(code format.Code, msg string, args ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(msg, args...)}
}

// Marshal writes state as gzip JSON. Gzip headers carry no time or name.
func Marshal(s *State) ([]byte, error) {
	return *new([]byte), notImplemented{}
}

// Unmarshal reads and checks state.
func Unmarshal(b []byte) (*State, error) {
	return *new(*State), notImplemented{}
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
	panic("not implemented")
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
	return *new(*State), *new(bool), notImplemented{}
}

// Candidate returns the stored candidate state.
func (d DirStore) Candidate() (*State, error) {
	return *new(*State), notImplemented{}
}

// SaveCandidate stores a candidate state.
func (d DirStore) SaveCandidate(s *State) error {
	return notImplemented{}
}

// Journal returns the current journal, or nil.
func (d DirStore) Journal() (*Journal, error) {
	return *new(*Journal), notImplemented{}
}

// SaveJournal durably records j.
func (d DirStore) SaveJournal(j *Journal) error {
	return notImplemented{}
}

// ClearJournal removes the journal.
func (d DirStore) ClearJournal() error {
	return notImplemented{}
}

// CheckNotBlocked fails when the journal blocks new work.
func (d DirStore) CheckNotBlocked() error {
	return notImplemented{}
}

// Commit promotes the stored candidate for a verified receipt.
func (d DirStore) Commit(r Receipt) error {
	return notImplemented{}
}

type notImplemented struct{}

func (notImplemented) Error() string { return "not implemented" }
