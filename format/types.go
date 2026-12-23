// Package format implements the tsuri-format-3 object codec (TSURI-005).
package format

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/jsonwire"
)

const (
	Magic          = "tsuri"
	Major          = 3
	Minor          = 0
	Analyser       = "tsuri-analysis-v1"
	Ranking        = "tsuri-ranking-v1"
	MaxStoredSize  = 8 << 20
	MaxDecodedSize = 16 << 20
	MaxLevels      = 8
)

type Kind uint8

const (
	KindManifest Kind = iota + 1
	KindProfileIndex
	KindNode
	KindTermLeaf
	KindPostingChunk
	KindFilterLeaf
	KindMemberChunk
	KindSortLeaf
	KindFragment
	KindPageLeaf
)

func (k Kind) Valid() bool   { return k >= KindManifest && k <= KindPageLeaf }
func (k Kind) Private() bool { return false }

type Role uint8

const (
	RoleTerms Role = iota + 1
	RolePostings
	RoleFilters
	RoleMembers
	RoleSorts
	RolePages
)

func (r Role) LeafKind() Kind {
	switch r {
	case RoleTerms:
		return KindTermLeaf
	case RolePostings:
		return KindPostingChunk
	case RoleFilters:
		return KindFilterLeaf
	case RoleMembers:
		return KindMemberChunk
	case RoleSorts:
		return KindSortLeaf
	case RolePages:
		return KindPageLeaf
	}
	return 0
}

// Digest is lower-case hexadecimal in Go/JSON and 32 raw bytes in CBOR.
type Digest string

func (d Digest) Valid() bool {
	if len(d) != 64 {
		return false
	}
	for i := range d {
		c := d[i]
		if c < '0' || c > '9' {
			if c < 'a' || c > 'f' {
				return false
			}
		}
	}
	return true
}

func (v Digest) MarshalCBOR() ([]byte, error) { return MarshalValue(v) }
func (v *Digest) UnmarshalCBOR(raw []byte) error {
	if v == nil {
		return fail(CodeInvalid, "nil value")
	}
	if err := wireItem(raw); err != nil {
		return err
	}
	r := valueReader{data: raw}
	v.readCBOR(&r)
	return r.done()
}

type Descriptor struct {
	_           struct{} `cbor:",toarray"`
	Kind        Kind     `json:"kind"`
	Digest      Digest   `json:"digest"`
	StoredSize  uint32   `json:"stored_size"`
	DecodedSize uint32   `json:"decoded_size"`
}

func (d Descriptor) Path() string {
	dir := "objects"
	if d.Kind == KindManifest || d.Kind == KindProfileIndex {
		dir = "manifests"
	}
	return dir + "/" + string(d.Digest) + ".cbor.gz"
}

func (d Descriptor) Validate(private bool) error {
	_ = private
	if !d.Kind.Valid() || !d.Digest.Valid() {
		return fail(CodeDescriptor, "invalid descriptor")
	}
	if d.StoredSize == 0 || d.DecodedSize == 0 || d.StoredSize > MaxStoredSize || d.DecodedSize > MaxDecodedSize {
		return fail(CodeSize, "descriptor size outside limits")
	}
	return nil
}

type KeyType uint8

const (
	TextKeyType KeyType = iota + 1
	IDKeyType
	DigestKeyType
)

// Key has one role-selected value on the wire.
type Key struct {
	Type   KeyType
	Text   string
	ID     uint32
	Digest Digest
}

func TextKey(s string) Key                 { return Key{Type: TextKeyType, Text: s} }
func IDKey(id uint32) Key                  { return Key{Type: IDKeyType, ID: id} }
func DigestKey(d Digest) Key               { return Key{Type: DigestKeyType, Digest: d} }
func (v Key) MarshalCBOR() ([]byte, error) { return MarshalValue(v) }
func (v *Key) UnmarshalCBOR(raw []byte) error {
	if v == nil {
		return fail(CodeInvalid, "nil value")
	}
	if err := wireItem(raw); err != nil {
		return err
	}
	r := valueReader{data: raw}
	v.readCBOR(&r)
	return r.done()
}

func (k Key) MarshalJSON() ([]byte, error) {
	switch k.Type {
	case TextKeyType:
		return jsonwire.AppendString(nil, k.Text), nil
	case IDKeyType:
		return strconv.AppendUint(nil, uint64(k.ID), 10), nil
	case DigestKeyType:
		b := append([]byte(`{"digest":`), jsonwire.AppendString(nil, string(k.Digest))...)
		return append(b, '}'), nil
	}
	return nil, fmt.Errorf("invalid key")
}

func Compare(a, b Key) int {
	if a.Type != b.Type {
		return int(a.Type) - int(b.Type)
	}
	switch a.Type {
	case TextKeyType:
		return strings.Compare(a.Text, b.Text)
	case IDKeyType:
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
	case DigestKeyType:
		return bytes.Compare([]byte(a.Digest), []byte(b.Digest))
	}
	return 0
}

type Root struct {
	_       struct{} `cbor:",toarray"`
	Role    Role
	Level   uint8
	Entries []Entry
}
type Node Root

type Entry struct {
	_     struct{} `cbor:",toarray"`
	Low   Key
	High  Key
	Child Descriptor
	Count uint32
}

// Manifest is the compact top-level generation map pointing to per-language ProfileIndex objects.
type Manifest struct {
	_        struct{} `cbor:",toarray"`
	Lineage  string
	Revision uint64
	Analyser string
	Ranking  string
	Assets   []Asset
	Profiles []ProfileRef
}

type Asset struct {
	_      struct{} `cbor:",toarray"`
	Path   string
	Digest Digest
	Size   uint32
}

type ProfileRef struct {
	_         struct{} `cbor:",toarray"`
	Name      string
	Documents uint32
	Index     Descriptor
}

// ProfileIndex holds one language profile's routing roots and co-located document columns.
type ProfileIndex struct {
	_          struct{} `cbor:",toarray"`
	Analyser   string
	Ranking    string
	Name       string
	Documents  uint32
	Fields     []Field
	Terms      Root
	Filters    Root
	Pages      Root
	Sorts      []SortRoot
	DocDeltas  []uint32
	URLRanks   []uint32
	FieldWords []uint32
}

// PageRow maps a delta-encoded document ID to its Fragment descriptor inside a PageLeaf.
type PageRow struct {
	_           struct{} `cbor:",toarray"`
	DocDelta    uint32
	Digest      Digest
	StoredSize  uint32
	DecodedSize uint32
}

func (p PageRow) Fragment() Descriptor {
	return Descriptor{Kind: KindFragment, Digest: p.Digest, StoredSize: p.StoredSize, DecodedSize: p.DecodedSize}
}

type PageLeaf struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Pages   []PageRow
}

// Page holds one expanded document's scoring metadata in memory.
type Page struct {
	DocDelta uint32
	URLRank  uint32
	Words    []uint32
}

// ExpandPages returns absolute-ID Page views backed by ProfileIndex's flat FieldWords slice.
func (p ProfileIndex) ExpandPages() []Page {
	fc := len(p.Fields)
	out := make([]Page, len(p.DocDeltas))
	var abs uint32
	for i, d := range p.DocDeltas {
		abs += d
		var w []uint32
		if fc > 0 && (i+1)*fc <= len(p.FieldWords) {
			w = p.FieldWords[i*fc : (i+1)*fc : (i+1)*fc]
		}
		var rank uint32
		if i < len(p.URLRanks) {
			rank = p.URLRanks[i]
		}
		out[i] = Page{DocDelta: abs, URLRank: rank, Words: w}
	}
	return out
}

// PageInExpanded binary-searches an expanded absolute-ID Page slice.
func PageInExpanded(expanded []Page, id uint32) (Page, bool) {
	i, ok := slices.BinarySearchFunc(expanded, id, func(row Page, target uint32) int {
		return cmp.Compare(row.DocDelta, target)
	})
	if !ok {
		return Page{}, false
	}
	return expanded[i], true
}

type Field struct {
	_          struct{} `cbor:",toarray"`
	Name       string
	Documents  uint32
	TotalWords uint64
}

type SortRoot struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Type  uint8
	Root  Root
}

// TermList front-codes sorted Term keys on the wire while exposing full Keys in Go.
type TermList []Term

type TermLeaf struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Terms    TermList
}

// Term is one retrieval key in one field (Field indexes ProfileIndex.Fields).
// Surfaces holds non-Key surface strings; Run.Surface == 0 denotes Key itself,
// and Run.Surface == k (k >= 1) denotes Surfaces[k-1].
type Term struct {
	_        struct{} `cbor:",toarray"`
	Key      string
	Field    uint8
	DF       uint32
	Surfaces []string
	Body     PostingBody
}

// TermKey encodes (key, fieldIdx) using 1+fieldIdx (0x01..0x7f) after NUL so
// keys contain one NUL, remain valid UTF-8 for <=126 fields, and sort compactly.
func TermKey(key string, field uint8) Key {
	var b [2]byte
	b[0] = 0
	if field < 127 {
		b[1] = 1 + field
		return TextKey(key + string(b[:]))
	}
	return TextKey(key + "\x00" + string(rune(1+uint32(field))))
}

func (t Term) TreeKey() Key { return TermKey(t.Key, t.Field) }

// LessSurface orders Key (index 0) before non-Key surfaces in UTF-8 byte order.
func LessSurface(key, a, b string) bool {
	if a == b {
		return false
	}
	if a == key {
		return true
	}
	if b == key {
		return false
	}
	return a < b
}

type DocRun struct {
	_         struct{} `cbor:",toarray"`
	Weight    uint8
	Flags     uint8
	Surface   string
	Positions []uint32
}

type DocPosting struct {
	_     struct{} `cbor:",toarray"`
	DocID uint32
	Runs  []DocRun
}

// DocPostingWeights returns the winning-position primary and variant weight sums for one DocPosting.
func DocPostingWeights(dp DocPosting) (uint32, uint32) {
	if len(dp.Runs) == 1 {
		r := dp.Runs[0]
		total := uint32(r.Weight) * uint32(len(r.Positions))
		if r.Flags&FlagVariant != 0 {
			return 0, total
		}
		return total, 0
	}
	type posHit struct {
		pos     uint32
		val     uint16
		weight  uint8
		variant bool
	}
	var hits []posHit
	for _, r := range dp.Runs {
		isVar := r.Flags&FlagVariant != 0
		val := uint16(r.Weight) * 2
		if isVar {
			val = uint16(r.Weight)
		}
		var pos uint32
		for _, delta := range r.Positions {
			pos += delta
			hits = append(hits, posHit{pos: pos, val: val, weight: r.Weight, variant: isVar})
		}
	}
	slices.SortFunc(hits, func(a, b posHit) int {
		if c := cmp.Compare(a.pos, b.pos); c != 0 {
			return c
		}
		if c := cmp.Compare(b.val, a.val); c != 0 {
			return c
		}
		if a.variant != b.variant {
			if !a.variant {
				return -1
			}
			return 1
		}
		return 0
	})
	var prim, vari uint32
	for j, h := range hits {
		if j > 0 && hits[j-1].pos == h.pos {
			continue
		}
		if h.variant {
			vari += uint32(h.weight)
		} else {
			prim += uint32(h.weight)
		}
	}
	return prim, vari
}

// ComputePostingSummary derives exact delta-encoded document IDs and per-document
// winning-position primary and variant weight sums for BM25 scoring of chunked terms.
func ComputePostingSummary(docs []DocPosting) ([]uint32, []uint32, []uint32, error) {
	n := len(docs)
	sDocs := make([]uint32, n)
	sPrim := make([]uint32, n)
	sVar := make([]uint32, n)
	type posHit struct {
		pos     uint32
		val     uint16
		weight  uint8
		variant bool
	}
	var scratch []posHit
	var prev uint32
	for i, dp := range docs {
		if i > 0 && dp.DocID <= prev {
			return nil, nil, nil, fail(CodeOrder, "document IDs")
		}
		d := dp.DocID
		if i > 0 {
			d = dp.DocID - prev
		}
		prev = dp.DocID
		sDocs[i] = d
		if len(dp.Runs) == 1 {
			r := dp.Runs[0]
			total := uint32(r.Weight) * uint32(len(r.Positions))
			if r.Flags&FlagVariant != 0 {
				sVar[i] = total
			} else {
				sPrim[i] = total
			}
			continue
		}
		scratch = scratch[:0]
		for _, r := range dp.Runs {
			isVar := r.Flags&FlagVariant != 0
			val := uint16(r.Weight) * 2
			if isVar {
				val = uint16(r.Weight)
			}
			var pos uint32
			for _, delta := range r.Positions {
				pos += delta
				scratch = append(scratch, posHit{pos: pos, val: val, weight: r.Weight, variant: isVar})
			}
		}
		slices.SortFunc(scratch, func(a, b posHit) int {
			if c := cmp.Compare(a.pos, b.pos); c != 0 {
				return c
			}
			if c := cmp.Compare(b.val, a.val); c != 0 {
				return c
			}
			if a.variant != b.variant {
				if !a.variant {
					return -1
				}
				return 1
			}
			return 0
		})
		var prim, vari uint32
		for j, h := range scratch {
			if j > 0 && scratch[j-1].pos == h.pos {
				continue
			}
			if h.variant {
				vari += uint32(h.weight)
			} else {
				prim += uint32(h.weight)
			}
		}
		sPrim[i] = prim
		sVar[i] = vari
	}
	return sDocs, sPrim, sVar, nil
}

// PackPostings builds a sorted non-Key surface dictionary and packed Postings.
func PackPostings(key string, docs []DocPosting, deltaIDs bool) ([]string, []Posting, error) {
	var surfSet []string
	for _, dp := range docs {
		for _, r := range dp.Runs {
			if r.Surface != key {
				surfSet = append(surfSet, r.Surface)
			}
		}
	}
	if len(surfSet) > 1 {
		slices.Sort(surfSet)
		surfSet = slices.Compact(surfSet)
	}
	surfaces := []string{}
	if len(surfSet) > 0 {
		surfaces = surfSet
	}
	out := make([]Posting, len(docs))
	var prev uint32
	for i, dp := range docs {
		if i > 0 && dp.DocID <= prev {
			return nil, nil, fail(CodeOrder, "document IDs")
		}
		d := dp.DocID
		if deltaIDs && i > 0 {
			d = dp.DocID - prev
		}
		prev = dp.DocID
		runs := make([]Run, len(dp.Runs))
		for j, r := range dp.Runs {
			var sidx uint32
			if r.Surface != key {
				pos, _ := slices.BinarySearch(surfaces, r.Surface)
				sidx = uint32(pos + 1)
			}
			runs[j] = Run{Weight: r.Weight, Flags: r.Flags, Surface: sidx, Positions: r.Positions}
		}
		out[i] = Posting{DocDelta: d, Runs: runs}
	}
	return surfaces, out, nil
}

// UnpackPostings resolves delta-encoded Postings and their dictionary into absolute-ID DocPostings.
func UnpackPostings(key string, surfaces []string, postings []Posting) ([]DocPosting, error) {
	out := make([]DocPosting, len(postings))
	var abs uint64
	for i, p := range postings {
		abs += uint64(p.DocDelta)
		if abs > math.MaxUint32 {
			return nil, fail(CodeOverflow, "absolute ID")
		}
		runs := make([]DocRun, len(p.Runs))
		for j, r := range p.Runs {
			s, ok := SurfaceAt(key, surfaces, r.Surface)
			if !ok {
				return nil, fail(CodeInvalid, "surface index out of range")
			}
			runs[j] = DocRun{Weight: r.Weight, Flags: r.Flags, Surface: s, Positions: r.Positions}
		}
		out[i] = DocPosting{DocID: uint32(abs), Runs: runs}
	}
	return out, nil
}

// SurfaceAt resolves Run.Surface against key and surfaces (0 == key, k >= 1 == surfaces[k-1]).
func SurfaceAt(key string, surfaces []string, idx uint32) (string, bool) {
	if idx == 0 {
		return key, true
	}
	if int(idx-1) >= len(surfaces) {
		return "", false
	}
	return surfaces[idx-1], true
}

type PostingChunk struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Field    uint8
	Key      string
	Surfaces []string
	Postings []Posting
}

type Posting struct {
	_        struct{} `cbor:",toarray"`
	DocDelta uint32
	Runs     []Run
}

type Run struct {
	_         struct{} `cbor:",toarray"`
	Weight    uint8
	Flags     uint8
	Surface   uint32
	Positions []uint32
}

const (
	OriginBody      uint8 = 0
	OriginHeading   uint8 = 1
	OriginAttribute uint8 = 2
	KindWord        uint8 = 0
	KindCompound    uint8 = 1 << 2
	KindEmoji       uint8 = 2 << 2
	FlagVariant     uint8 = 1 << 4
)

type PostingBody struct {
	Chunked        bool
	Postings       []Posting
	Root           Root
	SummaryDocs    []uint32
	SummaryPrimary []uint32
	SummaryVariant []uint32
}

func (v PostingBody) MarshalCBOR() ([]byte, error) { return MarshalValue(v) }
func (v *PostingBody) UnmarshalCBOR(raw []byte) error {
	if v == nil {
		return fail(CodeInvalid, "nil value")
	}
	if err := wireItem(raw); err != nil {
		return err
	}
	r := valueReader{data: raw}
	v.readCBOR(&r)
	return r.done()
}

type FilterLeaf struct {
	_           struct{} `cbor:",toarray"`
	Profile     string
	Memberships []Membership
}

type Membership struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Value string
	Count uint32
	Body  MemberBody
}

type MemberBody struct {
	Chunked bool
	Docs    []uint32
	Root    Root
}

func (v MemberBody) MarshalCBOR() ([]byte, error) { return MarshalValue(v) }
func (v *MemberBody) UnmarshalCBOR(raw []byte) error {
	if v == nil {
		return fail(CodeInvalid, "nil value")
	}
	if err := wireItem(raw); err != nil {
		return err
	}
	r := valueReader{data: raw}
	v.readCBOR(&r)
	return r.done()
}

type MemberChunk struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Field   string
	Value   string
	Docs    []uint32
}

type SortLeaf struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Field   string
	Type    uint8
	Rows    []SortRow
}

type SortRow struct {
	_        struct{} `cbor:",toarray"`
	DocDelta uint32
	Value    string
}

// SpanList delta-encodes [SpanGaps, SpanLens] on the wire while exposing []Span in Go.
type SpanList []Span

type Fragment struct {
	_       struct{} `cbor:",toarray"`
	DocID   uint32
	URL     string
	Title   string
	Text    string
	Spans   SpanList
	Anchors []Anchor
	Meta    []Meta
	Filters []Filter
}

type Span struct {
	Start uint32
	End   uint32
}

type Anchor struct {
	_       struct{} `cbor:",toarray"`
	ID      string
	Element string
	Text    string
	Start   uint32
	End     uint32
}

type Meta struct {
	_     struct{} `cbor:",toarray"`
	Key   string
	Value string
}

type Filter struct {
	_      struct{} `cbor:",toarray"`
	Field  string
	Values []string
}

// FieldWords and DocSort remain Go value helpers for private record caching.
type FieldWords struct {
	Field uint8
	Words uint32
}

type FieldKeys struct {
	Field string
	Keys  []string
}

type DocSort struct {
	Field string
	Type  uint8
	Value string
}

// Record is one stored payload. Embedded roots are validated separately.
type Record interface {
	Kind() Kind
	Validate() error
}

func (Manifest) Kind() Kind            { return KindManifest }
func (ProfileIndex) Kind() Kind        { return KindProfileIndex }
func (Node) Kind() Kind                { return KindNode }
func (TermLeaf) Kind() Kind            { return KindTermLeaf }
func (PostingChunk) Kind() Kind        { return KindPostingChunk }
func (FilterLeaf) Kind() Kind          { return KindFilterLeaf }
func (MemberChunk) Kind() Kind         { return KindMemberChunk }
func (SortLeaf) Kind() Kind            { return KindSortLeaf }
func (Fragment) Kind() Kind            { return KindFragment }
func (PageLeaf) Kind() Kind            { return KindPageLeaf }
func (r Manifest) Validate() error     { return validate(r) }
func (r ProfileIndex) Validate() error { return validate(r) }
func (r Node) Validate() error         { return validate(r) }
func (r TermLeaf) Validate() error     { return validate(r) }
func (r PostingChunk) Validate() error { return validate(r) }
func (r FilterLeaf) Validate() error   { return validate(r) }
func (r MemberChunk) Validate() error  { return validate(r) }
func (r SortLeaf) Validate() error     { return validate(r) }
func (r Fragment) Validate() error     { return validate(r) }
func (r PageLeaf) Validate() error     { return validate(r) }
