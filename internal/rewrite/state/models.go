package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

const PointerSchema = "tsuri-state-2"
const JournalSchema = "tsuri-journal-2"
const PointerLimit = 4 << 20
const JournalLimit = 64 << 10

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
func tuple(data []byte, n int) ([]json.RawMessage, error) {
	var parts []json.RawMessage
	if e := decodeJSON(data, &parts); e != nil {
		return nil, e
	}
	if len(parts) != n {
		return nil, fail(CodeCorruptState, "tuple arity")
	}
	for _, p := range parts {
		if !nonNull(p) {
			return nil, fail(CodeCorruptState, "null tuple field")
		}
	}
	return parts, nil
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

type Generation struct {
	Revision                  uint64
	Manifest                  format.Descriptor
	Docs, Keys, URLs          Root
	PublishedAt, SupersededAt string
}

func (g Generation) MarshalJSON() ([]byte, error) {
	return json.Marshal([7]any{g.Revision, g.Manifest, g.Docs, g.Keys, g.URLs, g.PublishedAt, g.SupersededAt})
}
func (g *Generation) UnmarshalJSON(data []byte) error {
	parts, e := tuple(data, 7)
	if e != nil {
		return e
	}
	var v Generation
	for i, target := range []any{&v.Revision, &v.Manifest, &v.Docs, &v.Keys, &v.URLs, &v.PublishedAt, &v.SupersededAt} {
		if i == 1 {
			v.Manifest, e = descriptor(parts[i])
		} else {
			e = decodeJSON(parts[i], target)
		}
		if e != nil {
			return e
		}
	}
	*g = v
	return nil
}

type Pointer struct {
	Schema    string            `json:"schema"`
	Lineage   string            `json:"lineage"`
	Revision  uint64            `json:"revision"`
	Analyser  string            `json:"analyser"`
	Config    Config            `json:"config"`
	Docs      Root              `json:"docs"`
	Keys      Root              `json:"keys"`
	URLs      Root              `json:"urls"`
	Intervals Root              `json:"intervals"`
	IDs       Registry          `json:"ids"`
	Retained  []Generation      `json:"retained"`
	Manifest  format.Descriptor `json:"manifest"`
	HeadTag   format.Digest     `json:"head_tag"`
}

func (p Pointer) Validate(published bool) error {
	if p.Schema != PointerSchema || p.Analyser != format.Analyser || !keyValid(p.Lineage) || p.Revision == 0 || !p.HeadTag.Valid() {
		return fail(CodeCorruptState, "pointer schema, analyser or identity")
	}
	if e := p.Config.Validate(); e != nil {
		return e
	}
	if e := manifest(p.Manifest); e != nil {
		return e
	}
	if e := p.IDs.Validate(); e != nil {
		return e
	}
	for _, r := range []struct {
		root Root
		role format.Role
	}{{p.Docs, format.RoleDocs}, {p.Keys, format.RoleKeys}, {p.URLs, format.RoleKeys}, {p.Intervals, format.RoleIntervals}} {
		if e := r.root.validate(r.role); e != nil {
			return e
		}
	}
	docs, _, e := tree.Totals(p.Docs.Native())
	if e != nil {
		return corrupt(e)
	}
	keys, _, e := tree.Totals(p.Keys.Native())
	if e != nil {
		return corrupt(e)
	}
	urls, _, e := tree.Totals(p.URLs.Native())
	if e != nil {
		return corrupt(e)
	}
	if docs != keys || docs != urls || uint64(docs)+uint64(len(p.IDs.Quarantine)) != p.IDs.Next {
		return fail(CodeCorruptState, "docs/keys/urls/registry count mismatch")
	}
	if len(p.Docs.Entries) != 0 && uint64(p.Docs.Entries[len(p.Docs.Entries)-1].High.ID) >= p.IDs.Next {
		return fail(CodeCorruptState, "docs root range exceeds issued IDs")
	}
	revisions := make([]uint64, len(p.Retained))
	active := false
	for i, g := range p.Retained {
		if g.Revision == 0 || g.Revision > p.Revision || i > 0 && p.Retained[i-1].Revision >= g.Revision || !utc(g.PublishedAt) || g.SupersededAt != "" && !utc(g.SupersededAt) || i < len(p.Retained)-1 && g.SupersededAt == "" {
			return fail(CodeCorruptState, "retained generation order or dates")
		}
		publishedAt, _ := time.Parse(time.RFC3339Nano, g.PublishedAt)
		if g.SupersededAt != "" {
			end, _ := time.Parse(time.RFC3339Nano, g.SupersededAt)
			if end.Before(publishedAt) {
				return fail(CodeCorruptState, "retained end precedes publication")
			}
		}
		if i > 0 {
			end, _ := time.Parse(time.RFC3339Nano, p.Retained[i-1].SupersededAt)
			if publishedAt.Before(end) {
				return fail(CodeCorruptState, "retained generation lifetimes overlap")
			}
		}
		if e := manifest(g.Manifest); e != nil {
			return e
		}
		if e := g.Docs.validate(format.RoleDocs); e != nil {
			return e
		}
		if e := g.Keys.validate(format.RoleKeys); e != nil {
			return e
		}
		if e := g.URLs.validate(format.RoleKeys); e != nil {
			return e
		}
		dc, _, e := tree.Totals(g.Docs.Native())
		if e != nil {
			return corrupt(e)
		}
		kc, _, e := tree.Totals(g.Keys.Native())
		if e != nil {
			return corrupt(e)
		}
		uc, _, e := tree.Totals(g.URLs.Native())
		if e != nil {
			return corrupt(e)
		}
		if dc != kc || dc != uc {
			return fail(CodeCorruptState, "retained docs/keys/urls count mismatch")
		}
		if g.Revision == p.Revision {
			active = true
			if g.Manifest != p.Manifest || !sameRoot(g.Docs, p.Docs) || !sameRoot(g.Keys, p.Keys) || !sameRoot(g.URLs, p.URLs) || g.SupersededAt != "" {
				return fail(CodeCorruptState, "current retention identity differs")
			}
		}
		revisions[i] = g.Revision
	}
	if published && (!active || len(p.Retained) == 0) {
		return fail(CodeCorruptState, "published generation is not retained")
	}
	for _, row := range p.IDs.Quarantine {
		if row.Revision > p.Revision {
			return fail(CodeCorruptState, "ID released in a future revision")
		}
	}
	if _, _, e = p.IDs.Allocate(nil, nil, revisions); e != nil {
		return corrupt(e)
	}
	return nil
}
func manifest(d format.Descriptor) error {
	if e := d.Validate(false); e != nil {
		return corrupt(e)
	}
	if d.Kind != format.KindManifest || d.StoredSize > 256<<10 {
		return fail(CodeCorruptState, "manifest descriptor")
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
	f, e := fields(data, "schema", "lineage", "revision", "analyser", "config", "docs", "keys", "urls", "intervals", "ids", "retained", "manifest", "head_tag")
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
func ContentDigest(p Pointer) (format.Digest, error) {
	p.Retained = nil
	b, e := EncodePointer(p)
	if e != nil {
		return "", e
	}
	return sum(b), nil
}

type Snapshot struct {
	Pointer Pointer
	Digest  format.Digest
}

type Receipt struct {
	Lineage        string        `json:"lineage"`
	Revision       uint64        `json:"revision"`
	ParentManifest format.Digest `json:"parent_manifest"`
	Manifest       format.Digest `json:"manifest"`
	HeadTag        format.Digest `json:"head_tag"`
	Verified       bool          `json:"verified"`
	DryRun         bool          `json:"dry_run"`
	VerifiedAt     string        `json:"verified_at"`
}

func (r *Receipt) UnmarshalJSON(data []byte) error {
	if _, e := fields(data, "lineage", "revision", "parent_manifest", "manifest", "head_tag", "verified", "dry_run", "verified_at"); e != nil {
		return e
	}
	type plain Receipt
	var value plain
	if e := decodeJSON(data, &value); e != nil {
		return e
	}
	*r = Receipt(value)
	return nil
}
func (r Receipt) matches(j Journal) bool {
	return r.Lineage == j.Lineage && r.Revision == j.Revision && r.ParentManifest == j.ParentManifest && r.Manifest == j.Manifest.Digest && r.HeadTag == j.HeadTag
}
func (r Receipt) validVerified(j Journal) bool {
	return r.Verified && !r.DryRun && r.matches(j) && utc(r.VerifiedAt)
}

type Phase string

const (
	PhasePrepared        Phase = "prepared"
	PhaseObjectsVerified Phase = "objects-verified"
	PhaseSwapPending     Phase = "head-swap-pending"
	PhaseVisible         Phase = "head-visible-unverified"
	PhaseVerified        Phase = "verified"
	PhaseConflict        Phase = "conflict"
)

type Journal struct {
	Schema           string            `json:"schema"`
	Analyser         string            `json:"analyser"`
	Phase            Phase             `json:"phase"`
	Lineage          string            `json:"lineage"`
	Revision         uint64            `json:"revision"`
	Manifest         format.Descriptor `json:"manifest"`
	HeadTag          format.Digest     `json:"head_tag"`
	ContentDigest    format.Digest     `json:"content_digest"`
	CandidatePointer format.Digest     `json:"candidate_pointer"`
	ParentRevision   uint64            `json:"parent_revision"`
	ParentManifest   format.Digest     `json:"parent_manifest"`
	ParentHeadTag    format.Digest     `json:"parent_head_tag"`
	ParentPointer    format.Digest     `json:"parent_pointer"`
	ParentETag       string            `json:"parent_etag"`
	Receipt          Receipt           `json:"receipt"`
}

func (j Journal) Validate() error {
	if j.Schema != JournalSchema || j.Analyser != format.Analyser || !keyValid(j.Lineage) || j.Revision == 0 || !j.HeadTag.Valid() || !j.ContentDigest.Valid() {
		return fail(CodeCorruptState, "journal schema, analyser or identity")
	}
	switch j.Phase {
	case PhasePrepared, PhaseObjectsVerified, PhaseSwapPending, PhaseVisible, PhaseVerified, PhaseConflict:
	default:
		return fail(CodeCorruptState, "unknown journal phase")
	}
	if e := manifest(j.Manifest); e != nil {
		return e
	}
	next, e := NextRevision(j.ParentRevision)
	if e != nil || next != j.Revision {
		return fail(CodeCorruptState, "journal revision chain")
	}
	if j.ParentRevision == 0 {
		if j.ParentManifest != "" || j.ParentPointer != "" || j.ParentHeadTag != "" || j.ParentETag != "" {
			return fail(CodeCorruptState, "first journal has a parent")
		}
	} else if !j.ParentManifest.Valid() || !j.ParentPointer.Valid() || !j.ParentHeadTag.Valid() || !keyValid(j.ParentETag) {
		return fail(CodeCorruptState, "journal parent identity")
	}
	if j.Phase == PhaseVerified {
		if !j.CandidatePointer.Valid() || !j.Receipt.validVerified(j) {
			return fail(CodeCorruptState, "journal verification identity")
		}
	} else if j.CandidatePointer != "" || j.Receipt != (Receipt{}) {
		return fail(CodeCorruptState, "unverified journal carries a receipt")
	}
	return nil
}
func NewJournal(parent *Snapshot, candidate Snapshot, parentETag string) (Journal, error) {
	p := candidate.Pointer
	if e := p.Validate(false); e != nil {
		return Journal{}, e
	}
	content, e := ContentDigest(p)
	if e != nil {
		return Journal{}, e
	}
	j := Journal{Schema: JournalSchema, Analyser: format.Analyser, Phase: PhasePrepared, Lineage: p.Lineage, Revision: p.Revision, Manifest: p.Manifest, HeadTag: p.HeadTag, ContentDigest: content}
	if parent != nil {
		if e = parent.Pointer.Validate(true); e != nil {
			return Journal{}, e
		}
		if p.Lineage != parent.Pointer.Lineage || !parent.Digest.Valid() {
			return Journal{}, fail(CodeCorruptState, "candidate lineage or parent digest")
		}
		j.ParentRevision, j.ParentManifest, j.ParentHeadTag, j.ParentPointer, j.ParentETag = parent.Pointer.Revision, parent.Pointer.Manifest.Digest, parent.Pointer.HeadTag, parent.Digest, parentETag
	}
	return j, j.Validate()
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
	f, e := fields(data, "schema", "analyser", "phase", "lineage", "revision", "manifest", "head_tag", "content_digest", "candidate_pointer", "parent_revision", "parent_manifest", "parent_head_tag", "parent_pointer", "parent_etag", "receipt")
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
