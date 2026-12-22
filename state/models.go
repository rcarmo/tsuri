package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

const (
	PointerSchema = "tsuri-state-3"
	JournalSchema = "tsuri-journal-3"
	PointerLimit  = 1 << 20
	JournalLimit  = 64 << 10
)

type Config struct {
	FormatMinor uint32   `json:"format_minor"`
	Metadata    []string `json:"metadata"`
}

func (c Config) MarshalJSON() ([]byte, error) {
	type plain Config
	if c.Metadata == nil {
		c.Metadata = []string{}
	}
	return json.Marshal(plain(c))
}

func (c *Config) UnmarshalJSON(data []byte) error {
	if _, e := fields(data, "format_minor", "metadata"); e != nil {
		return e
	}
	type plain Config
	var value plain
	if e := decodeJSON(data, &value); e != nil {
		return e
	}
	*c = Config(value)
	return nil
}

func (c Config) Validate() error {
	if c.FormatMinor != format.Minor {
		return fail(CodeCorruptState, "unsupported state configuration")
	}
	for i, s := range c.Metadata {
		if s == "title" || !keyValid(s) || i > 0 && c.Metadata[i-1] >= s {
			return fail(CodeCorruptState, "metadata selection requires ordered unique non-reserved names")
		}
	}
	return nil
}

func fields(data []byte, names ...string) (map[string]json.RawMessage, error) {
	var result map[string]json.RawMessage
	if e := decodeJSON(data, &result); e != nil {
		return nil, e
	}
	if len(result) != len(names) {
		return nil, fail(CodeCorruptState, "missing or unknown state fields")
	}
	for _, name := range names {
		if !nonNull(result[name]) {
			return nil, fail(CodeCorruptState, "missing or null %s", name)
		}
	}
	return result, nil
}

func sum(data []byte) format.Digest {
	h := sha256.Sum256(data)
	return format.Digest(hex.EncodeToString(h[:]))
}

func corrupt(e error) error {
	if e == nil {
		return nil
	}
	if CodeOf(e) == CodeCorruptState {
		return e
	}
	return &Error{Code: CodeCorruptState, Message: e.Error(), Cause: e}
}

func utc(s string) bool {
	if !strings.HasSuffix(s, "Z") {
		return false
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	return e == nil && !t.IsZero()
}

// Generation records one retained published manifest for N-generation GC.
type Generation struct {
	Revision    uint64            `json:"revision"`
	Manifest    format.Descriptor `json:"manifest"`
	PublishedAt string            `json:"published_at"`
}

// Pointer is the compact root.json state; records, IDs and terms live in binary files.
type Pointer struct {
	Schema   string            `json:"schema"`
	Lineage  string            `json:"lineage"`
	Revision uint64            `json:"revision"`
	Analyser string            `json:"analyser"`
	Config   Config            `json:"config"`
	Manifest format.Descriptor `json:"manifest"`
	HeadTag  format.Digest     `json:"head_tag"`
	Retained []Generation      `json:"retained"`
}

func checkManifestDescriptor(d format.Descriptor) error {
	if e := d.Validate(false); e != nil {
		return corrupt(e)
	}
	if d.Kind != format.KindManifest || d.StoredSize > format.MaxManifestStoredSize {
		return fail(CodeCorruptState, "manifest descriptor")
	}
	return nil
}

func (p Pointer) Validate(published bool) error {
	if p.Schema != PointerSchema || p.Analyser != format.Analyser || !keyValid(p.Lineage) || p.Revision == 0 || !p.HeadTag.Valid() {
		return fail(CodeCorruptState, "pointer schema, analyser or identity")
	}
	if e := p.Config.Validate(); e != nil {
		return e
	}
	if e := checkManifestDescriptor(p.Manifest); e != nil {
		return e
	}
	active := false
	for i, g := range p.Retained {
		if g.Revision == 0 || g.Revision > p.Revision || (i > 0 && p.Retained[i-1].Revision >= g.Revision) || !utc(g.PublishedAt) {
			return fail(CodeCorruptState, "retained generation order or timestamp")
		}
		if e := checkManifestDescriptor(g.Manifest); e != nil {
			return e
		}
		if g.Revision == p.Revision {
			active = true
			if g.Manifest != p.Manifest {
				return fail(CodeCorruptState, "active generation manifest differs")
			}
		}
	}
	if published && (!active || len(p.Retained) == 0) {
		return fail(CodeCorruptState, "published generation is not retained")
	}
	return nil
}

func EncodePointer(p Pointer) ([]byte, error) {
	if e := p.Validate(false); e != nil {
		return nil, e
	}
	if p.Retained == nil {
		p.Retained = []Generation{}
	}
	b, e := json.Marshal(p)
	if e != nil {
		return nil, corrupt(e)
	}
	if len(b) > PointerLimit {
		return nil, fail(CodeCorruptState, "pointer size limit")
	}
	return b, nil
}

func DecodePointer(data []byte, published bool) (Pointer, error) {
	var p Pointer
	if len(data) > PointerLimit {
		return p, fail(CodeCorruptState, "pointer size limit")
	}
	f, e := fields(data, "schema", "lineage", "revision", "analyser", "config", "manifest", "head_tag", "retained")
	if e != nil {
		return p, corrupt(e)
	}
	if _, e = descriptor(f["manifest"]); e != nil {
		return p, corrupt(e)
	}
	if e := decodeJSON(data, &p); e != nil {
		return Pointer{}, corrupt(e)
	}
	if e := p.Validate(published); e != nil {
		return Pointer{}, e
	}
	return p, nil
}

type Snapshot struct {
	Pointer Pointer
	Digest  format.Digest
}

// Phase tracks the 3-state local publication journal.
type Phase string

const (
	PhasePrepared       Phase = "prepared"
	PhaseObjectsWritten Phase = "objects-written"
	PhaseHeadReplaced   Phase = "head-replaced"
)

type Journal struct {
	Schema           string            `json:"schema"`
	Phase            Phase             `json:"phase"`
	Lineage          string            `json:"lineage"`
	Revision         uint64            `json:"revision"`
	Manifest         format.Descriptor `json:"manifest"`
	HeadTag          format.Digest     `json:"head_tag"`
	CandidatePointer format.Digest     `json:"candidate_pointer"`
	ParentRevision   uint64            `json:"parent_revision"`
	ParentPointer    format.Digest     `json:"parent_pointer"`
	PublishedAt      string            `json:"published_at"`
}

func (j Journal) Validate() error {
	if j.Schema != JournalSchema || !keyValid(j.Lineage) || j.Revision == 0 || !j.HeadTag.Valid() || !j.CandidatePointer.Valid() || !utc(j.PublishedAt) {
		return fail(CodeCorruptState, "journal schema or identity")
	}
	switch j.Phase {
	case PhasePrepared, PhaseObjectsWritten, PhaseHeadReplaced:
	default:
		return fail(CodeCorruptState, "unknown journal phase")
	}
	if e := checkManifestDescriptor(j.Manifest); e != nil {
		return e
	}
	next, e := NextRevision(j.ParentRevision)
	if e != nil || next != j.Revision {
		return fail(CodeCorruptState, "journal revision chain")
	}
	if j.ParentRevision == 0 {
		if j.ParentPointer != "" {
			return fail(CodeCorruptState, "first journal has a parent pointer")
		}
	} else if !j.ParentPointer.Valid() {
		return fail(CodeCorruptState, "journal parent pointer")
	}
	return nil
}

func EncodeJournal(j Journal) ([]byte, error) {
	if e := j.Validate(); e != nil {
		return nil, e
	}
	b, e := json.Marshal(j)
	if e != nil {
		return nil, corrupt(e)
	}
	if len(b) > JournalLimit {
		return nil, fail(CodeCorruptState, "journal size limit")
	}
	return b, nil
}

func DecodeJournal(data []byte) (Journal, error) {
	var j Journal
	if len(data) > JournalLimit {
		return j, fail(CodeCorruptState, "journal size limit")
	}
	f, e := fields(data, "schema", "phase", "lineage", "revision", "manifest", "head_tag", "candidate_pointer", "parent_revision", "parent_pointer", "published_at")
	if e != nil {
		return j, corrupt(e)
	}
	if _, e = descriptor(f["manifest"]); e != nil {
		return j, corrupt(e)
	}
	if e := decodeJSON(data, &j); e != nil {
		return Journal{}, corrupt(e)
	}
	return j, j.Validate()
}

// Receipt reports a completed local publication into --index-dir.
type Receipt struct {
	Lineage     string        `json:"lineage"`
	Revision    uint64        `json:"revision"`
	Manifest    format.Digest `json:"manifest"`
	HeadTag     format.Digest `json:"head_tag"`
	PublishedAt string        `json:"published_at"`
}

func descriptor(data []byte) (format.Descriptor, error) {
	var d format.Descriptor
	if _, e := fields(data, "kind", "digest", "stored_size", "decoded_size"); e != nil {
		return d, e
	}
	e := decodeJSON(data, &d)
	return d, e
}
