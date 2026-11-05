// Package format implements the tsuri-format-2 object codec (TSURI-005).
package format

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

const (
	Magic          = "tsuri"
	Major          = 2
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
	KindNode
	KindTermLeaf
	KindPostingChunk
	KindFilterLeaf
	KindMemberChunk
	KindStatsLeaf
	KindValuesLeaf
	KindSortLeaf
	KindFragment
	KindDocLeaf      Kind = 64
	KindKeyLeaf      Kind = 65
	KindIntervalLeaf Kind = 66
)

func (k Kind) Valid() bool   { return k >= 1 && k <= 10 || k >= 64 && k <= 66 }
func (k Kind) Private() bool { return k >= 64 }

type Role uint8

const (
	RoleTerms Role = iota + 1
	RolePostings
	RoleFilters
	RoleMembers
	RoleStats
	RoleValues
	RoleSorts
	RoleDocs      Role = 64
	RoleKeys      Role = 65
	RoleIntervals Role = 66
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
	case RoleStats:
		return KindStatsLeaf
	case RoleValues:
		return KindValuesLeaf
	case RoleSorts:
		return KindSortLeaf
	case RoleDocs:
		return KindDocLeaf
	case RoleKeys:
		return KindKeyLeaf
	case RoleIntervals:
		return KindIntervalLeaf
	}
	return 0
}

// Digest is lower-case hexadecimal in Go/JSON and exactly 32 bytes in CBOR.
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
func (d Digest) MarshalCBOR() ([]byte, error) {
	if !d.Valid() {
		return nil, fail(CodeDescriptor, "invalid digest")
	}
	b, _ := hex.DecodeString(string(d))
	return encMode.Marshal(b)
}
func (d *Digest) UnmarshalCBOR(b []byte) error {
	if len(b) == 0 || b[0]>>5 != 2 {
		return fail(CodeMalformed, "digest must be a byte string")
	}
	var v []byte
	if err := decMode.Unmarshal(b, &v); err != nil {
		return typedError(err)
	}
	if len(v) != 32 {
		return fail(CodeMalformed, "digest must contain 32 bytes")
	}
	*d = Digest(hex.EncodeToString(v))
	return nil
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
	if d.Kind == KindManifest {
		dir = "manifests"
	}
	return dir + "/" + string(d.Digest) + ".cbor.gz"
}
func (d Descriptor) Validate(private bool) error {
	if !d.Kind.Valid() || !d.Digest.Valid() || d.Kind.Private() && !private {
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

func TextKey(s string) Key   { return Key{Type: TextKeyType, Text: s} }
func IDKey(id uint32) Key    { return Key{Type: IDKeyType, ID: id} }
func DigestKey(d Digest) Key { return Key{Type: DigestKeyType, Digest: d} }
func (k Key) MarshalCBOR() ([]byte, error) {
	switch k.Type {
	case TextKeyType:
		return encMode.Marshal(k.Text)
	case IDKeyType:
		return encMode.Marshal(k.ID)
	case DigestKeyType:
		return k.Digest.MarshalCBOR()
	}
	return nil, fail(CodeInvalid, "unknown key type")
}
func (k *Key) UnmarshalCBOR(b []byte) error {
	if len(b) == 0 {
		return fail(CodeTruncated, "missing key")
	}
	*k = Key{}
	switch b[0] >> 5 {
	case 0:
		k.Type = IDKeyType
		return typedError(decMode.Unmarshal(b, &k.ID))
	case 2:
		k.Type = DigestKeyType
		return k.Digest.UnmarshalCBOR(b)
	case 3:
		k.Type = TextKeyType
		return typedError(decMode.Unmarshal(b, &k.Text))
	}
	return fail(CodeMalformed, "invalid key type")
}
func (k Key) MarshalJSON() ([]byte, error) {
	switch k.Type {
	case TextKeyType:
		return json.Marshal(k.Text)
	case IDKeyType:
		return json.Marshal(k.ID)
	case DigestKeyType:
		return json.Marshal(struct {
			Digest Digest `json:"digest"`
		}{k.Digest})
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
	_         struct{} `cbor:",toarray"`
	Low       Key
	High      Key
	Child     Descriptor
	Count     uint32
	Aggregate []uint64
}
type Manifest struct {
	_        struct{} `cbor:",toarray"`
	Lineage  string
	Revision uint64
	Analyser string
	Ranking  string
	Assets   []Asset
	Profiles []Profile
}
type Asset struct {
	_      struct{} `cbor:",toarray"`
	Path   string
	Digest Digest
	Size   uint32
}
type Profile struct {
	_         struct{} `cbor:",toarray"`
	Name      string
	Documents uint32
	Fields    []Field
	Terms     Root // one terms tree for every field, keyed by TermKey
	Stats     Root
	Values    Root
	Filters   Root
	Sorts     []SortRoot
	Pages     []Page
}

// Page maps one profile document to its fragment, so result data loads the
// fragment without a values read. Rows ascend by ID and mirror the values rows.
type Page struct {
	_           struct{} `cbor:",toarray"`
	ID          uint32
	Digest      Digest
	StoredSize  uint32
	DecodedSize uint32
}

// Fragment returns the fragment descriptor of p.
func (p Page) Fragment() Descriptor {
	return Descriptor{Kind: KindFragment, Digest: p.Digest, StoredSize: p.StoredSize, DecodedSize: p.DecodedSize}
}

// PageOf returns the fragment of the document id, if the profile holds it.
func (p Profile) PageOf(id uint32) (Descriptor, bool) {
	i, ok := slices.BinarySearchFunc(p.Pages, id, func(row Page, id uint32) int { return cmp.Compare(row.ID, id) })
	if !ok {
		return Descriptor{}, false
	}
	return p.Pages[i].Fragment(), true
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
type TermLeaf struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Terms    []Term
}

// Term is one retrieval key in one field. A profile's terms tree orders terms
// by TermKey, so every field's entry for a key shares a leaf.
type Term struct {
	_     struct{} `cbor:",toarray"`
	Key   string
	Field string
	DF    uint32
	Body  PostingBody
}

// TermKey is the tree key of a retrieval key in a field. NUL sorts below every
// key byte, so a key prefix still routes to all of its fields.
func TermKey(key, field string) Key { return TextKey(key + "\x00" + field) }

// TreeKey returns the terms tree key of t.
func (t Term) TreeKey() Key { return TermKey(t.Key, t.Field) }

type PostingChunk struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Field    string
	Key      string
	Postings []Posting
}
type Posting struct {
	_         struct{} `cbor:",toarray"`
	DocDelta  uint32
	WordCount uint32
	Surfaces  []string
	Runs      []Run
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
	Chunked  bool
	Postings []Posting
	Root     Root
}

func (b PostingBody) MarshalCBOR() ([]byte, error) {
	if b.Chunked {
		return encMode.Marshal([]any{uint64(1), b.Root})
	}
	return encMode.Marshal([]any{uint64(0), b.Postings})
}
func (b *PostingBody) UnmarshalCBOR(raw []byte) error {
	*b = PostingBody{}
	tag, value, err := bodyParts(raw)
	if err != nil {
		return err
	}
	if tag == 0 {
		return typedError(decMode.Unmarshal(value, &b.Postings))
	}
	b.Chunked = true
	return typedError(decMode.Unmarshal(value, &b.Root))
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

func (b MemberBody) MarshalCBOR() ([]byte, error) {
	if b.Chunked {
		return encMode.Marshal([]any{uint64(1), b.Root})
	}
	return encMode.Marshal([]any{uint64(0), b.Docs})
}
func (b *MemberBody) UnmarshalCBOR(raw []byte) error {
	*b = MemberBody{}
	tag, value, err := bodyParts(raw)
	if err != nil {
		return err
	}
	if tag == 0 {
		return typedError(decMode.Unmarshal(value, &b.Docs))
	}
	b.Chunked = true
	return typedError(decMode.Unmarshal(value, &b.Root))
}
func bodyParts(raw []byte) (uint8, cbor.RawMessage, error) {
	// The common two-element form can borrow its payload after validating the
	// complete item. Decoders copy all data that survives the call.
	if len(raw) >= 3 && raw[0] == 0x82 && raw[1] <= 1 {
		if err := decMode.Wellformed(raw); err != nil {
			return 0, nil, typedError(err)
		}
		return raw[1], raw[2:], nil
	}
	var parts []cbor.RawMessage
	if err := decMode.Unmarshal(raw, &parts); err != nil {
		return 0, nil, typedError(err)
	}
	if len(parts) != 2 {
		return 0, nil, fail(CodeMalformed, "body must have two elements")
	}
	var tag uint8
	if err := decMode.Unmarshal(parts[0], &tag); err != nil {
		return 0, nil, typedError(err)
	}
	if tag > 1 {
		return 0, nil, fail(CodeInvalid, "unknown body tag")
	}
	return tag, parts[1], nil
}

type MemberChunk struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Field   string
	Value   string
	Docs    []uint32
}
type StatsLeaf struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Rows    []StatRow
}
type StatRow struct {
	_        struct{} `cbor:",toarray"`
	DocDelta uint32
	Fields   []FieldWords
}
type FieldWords struct {
	_     struct{} `cbor:",toarray"`
	Field uint8
	Words uint32
}
type ValuesLeaf struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Rows    []ValueRow
}
type ValueRow struct {
	_        struct{} `cbor:",toarray"`
	DocDelta uint32
	URL      string
	Fragment Descriptor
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
type Fragment struct {
	_       struct{} `cbor:",toarray"`
	DocID   uint32
	URL     string
	Title   string
	Text    string
	Spans   []Span
	Anchors []Anchor
	Meta    []Meta
	Filters []Filter
}
type Span struct {
	_     struct{} `cbor:",toarray"`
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
type DocLeaf struct {
	_    struct{} `cbor:",toarray"`
	Docs []DocRecord
}
type DocRecord struct {
	_           struct{} `cbor:",toarray"`
	DocID       uint32
	SourceKey   string
	Fingerprint Digest
	Profile     string
	URL         string
	FieldKeys   []FieldKeys
	Filters     []Filter
	Sorts       []DocSort
	Fragment    Descriptor
}
type FieldKeys struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Keys  []string
}
type DocSort struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Type  uint8
	Value string
}
type KeyLeaf struct {
	_    struct{} `cbor:",toarray"`
	Rows []KeyRow
}
type KeyRow struct {
	_         struct{} `cbor:",toarray"`
	SourceKey string
	DocID     uint32
}
type IntervalLeaf struct {
	_    struct{} `cbor:",toarray"`
	Rows []IntervalRow
}
type IntervalRow struct {
	_         struct{} `cbor:",toarray"`
	Digest    Digest
	Intervals []Interval
}
type Interval struct {
	_        struct{} `cbor:",toarray"`
	Added    uint64
	Released uint64
}

// Record is one stored payload. Embedded roots are validated separately.
type Record interface {
	Kind() Kind
	Validate() error
}

func (Manifest) Kind() Kind            { return KindManifest }
func (Node) Kind() Kind                { return KindNode }
func (TermLeaf) Kind() Kind            { return KindTermLeaf }
func (PostingChunk) Kind() Kind        { return KindPostingChunk }
func (FilterLeaf) Kind() Kind          { return KindFilterLeaf }
func (MemberChunk) Kind() Kind         { return KindMemberChunk }
func (StatsLeaf) Kind() Kind           { return KindStatsLeaf }
func (ValuesLeaf) Kind() Kind          { return KindValuesLeaf }
func (SortLeaf) Kind() Kind            { return KindSortLeaf }
func (Fragment) Kind() Kind            { return KindFragment }
func (DocLeaf) Kind() Kind             { return KindDocLeaf }
func (KeyLeaf) Kind() Kind             { return KindKeyLeaf }
func (IntervalLeaf) Kind() Kind        { return KindIntervalLeaf }
func (r Manifest) Validate() error     { return validate(r) }
func (r Node) Validate() error         { return validate(r) }
func (r TermLeaf) Validate() error     { return validate(r) }
func (r PostingChunk) Validate() error { return validate(r) }
func (r FilterLeaf) Validate() error   { return validate(r) }
func (r MemberChunk) Validate() error  { return validate(r) }
func (r StatsLeaf) Validate() error    { return validate(r) }
func (r ValuesLeaf) Validate() error   { return validate(r) }
func (r SortLeaf) Validate() error     { return validate(r) }
func (r Fragment) Validate() error     { return validate(r) }
func (r DocLeaf) Validate() error      { return validate(r) }
func (r KeyLeaf) Validate() error      { return validate(r) }
func (r IntervalLeaf) Validate() error { return validate(r) }
