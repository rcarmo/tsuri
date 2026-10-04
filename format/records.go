package format

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Occurrence flags in a posting run.
const (
	OriginBody      = 0
	OriginHeading   = 1
	OriginAttribute = 2

	KindWordFlag     = 0 << 2
	KindCompoundFlag = 1 << 2
	KindEmojiFlag    = 2 << 2

	VariantFlag = 1 << 4

	originMask = 0b11
	kindMask   = 0b1100
	flagMask   = originMask | kindMask | VariantFlag
)

// PostingsLeaf holds the postings of a sorted range of retrieval keys
// produced by one analyser version and language profile.
type PostingsLeaf struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Terms    []TermPostings
}

// RequireAnalyser returns a CodeAnalyser error unless the leaf was produced
// by analyser version and profile.
func (l *PostingsLeaf) RequireAnalyser(version, profile string) error {
	if l.Analyser != version || l.Profile != profile {
		return fail(CodeAnalyser, "postings from %s/%s, reader uses %s/%s", l.Analyser, l.Profile, version, profile)
	}
	return nil
}

// Occurrence is one indexed occurrence of a key.
type Occurrence struct {
	DocID    uint32
	Position uint32
	Surface  string
	Weight   uint8
	Origin   uint8
	Kind     uint8
	Variant  bool
}

// Occurrences expands t's postings in document, run and position order.
// It assumes t is from a validated leaf.
func (t TermPostings) Occurrences() []Occurrence {
	var out []Occurrence
	var doc uint32
	for _, d := range t.Docs {
		doc += d.DocDelta
		for _, r := range d.Runs {
			var pos uint32
			for _, delta := range r.Positions {
				pos += delta
				out = append(out, Occurrence{
					DocID: doc, Position: pos, Surface: t.Surfaces[r.Surface], Weight: r.Weight,
					Origin: r.Flags & originMask, Kind: r.Flags & kindMask, Variant: r.Flags&VariantFlag != 0,
				})
			}
		}
	}
	return out
}

// TermPostings is one retrieval key, the surface spellings that produced
// it and its document postings in ascending document order.
type TermPostings struct {
	_        struct{} `cbor:",toarray"`
	Key      string
	Surfaces []string
	Docs     []DocPosting
}

// DocPosting lists a document's occurrences of one key. DocDelta is the
// document ID for the first posting and the positive difference from the
// previous ID afterwards. WordCount is the document's display-token count.
type DocPosting struct {
	_         struct{} `cbor:",toarray"`
	DocDelta  uint32
	WordCount uint32
	Runs      []Run
}

// Run is a group of occurrences sharing weight, flags and surface. The first
// position is absolute; later entries are positive deltas.
type Run struct {
	_         struct{} `cbor:",toarray"`
	Weight    uint8
	Flags     uint8
	Surface   uint32
	Positions []uint32
}

// Kind implements Record.
func (*PostingsLeaf) Kind() Kind { return KindPostings }

// Validate implements Record.
func (l *PostingsLeaf) Validate() error {
	if l.Analyser == "" || l.Profile == "" || len(l.Terms) == 0 {
		return fail(CodeInvalid, "postings leaf without analyser version, profile or terms")
	}
	for i, t := range l.Terms {
		if t.Key == "" {
			return fail(CodeInvalid, "empty key at term %d", i)
		}
		if i > 0 && l.Terms[i-1].Key >= t.Key {
			return orderOrDuplicate(l.Terms[i-1].Key == t.Key, "key %q", t.Key)
		}
		if len(t.Surfaces) == 0 || len(t.Docs) == 0 {
			return fail(CodeInvalid, "key %q has no surfaces or postings", t.Key)
		}
		seen := map[string]bool{}
		for _, s := range t.Surfaces {
			if s == "" || seen[s] {
				return fail(CodeDuplicate, "empty or duplicate surface %q for key %q", s, t.Key)
			}
			seen[s] = true
		}
		var doc uint64
		for j, d := range t.Docs {
			if j > 0 && d.DocDelta == 0 {
				return fail(CodeDuplicate, "duplicate document in postings of %q", t.Key)
			}
			doc += uint64(d.DocDelta)
			if doc > 0xFFFFFFFF {
				return fail(CodeOverflow, "document ID overflows in postings of %q", t.Key)
			}
			if err := validateRuns(d, len(t.Surfaces)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRuns(d DocPosting, surfaces int) error {
	if len(d.Runs) == 0 {
		return fail(CodeInvalid, "posting without occurrences")
	}
	for i, r := range d.Runs {
		if r.Flags&^flagMask != 0 || r.Flags&originMask > OriginAttribute || r.Flags&kindMask > KindEmojiFlag {
			return fail(CodeInvalid, "run flags %#x", r.Flags)
		}
		if int(r.Surface) >= surfaces {
			return fail(CodeInvalid, "surface index %d of %d", r.Surface, surfaces)
		}
		if len(r.Positions) == 0 {
			return fail(CodeInvalid, "run without positions")
		}
		if i > 0 && !runLess(d.Runs[i-1], r) {
			return orderOrDuplicate(!runLess(r, d.Runs[i-1]), "run (%d, %#x, %d)", r.Weight, r.Flags, r.Surface)
		}
		var pos uint64
		for j, delta := range r.Positions {
			if j > 0 && delta == 0 {
				return fail(CodeDuplicate, "repeated position in run")
			}
			pos += uint64(delta)
			if pos >= uint64(d.WordCount) {
				return fail(CodeInvalidSpan, "position %d outside %d tokens", pos, d.WordCount)
			}
		}
	}
	return nil
}

func runLess(a, b Run) bool {
	if a.Weight != b.Weight {
		return a.Weight < b.Weight
	}
	if a.Flags != b.Flags {
		return a.Flags < b.Flags
	}
	return a.Surface < b.Surface
}

// DocValues holds per-document values for a sorted range of live IDs.
type DocValues struct {
	_    struct{} `cbor:",toarray"`
	Docs []DocValue
}

// DocValue describes one live document. Fragment is the SHA-256 of the
// document's stored fragment object.
type DocValue struct {
	_          struct{} `cbor:",toarray"`
	DocID      uint32
	Language   string
	URL        string
	WordCount  uint32
	Fragment   string
	FragStored uint32
	FragSize   uint32
	Sorts      []SortField
}

// Sort value types (TSURI-009.17).
const (
	SortTypeNumber uint8 = 0
	SortTypeString uint8 = 1
)

// SortField is a document's typed value for one sort field. A number is
// written as canonical number text.
type SortField struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Type  uint8
	Value string
}

// CanonicalNumber writes a finite double as canonical number text:
// shortest round-trip form, with -0 written as 0.
func CanonicalNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// IsCanonicalNumber reports whether s is the canonical text of a finite
// double.
func IsCanonicalNumber(s string) bool {
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) && CanonicalNumber(v) == s
}

// FieldText reports whether s is a valid field name or value: non-empty,
// valid UTF-8 and without U+0000 (TSURI-009.16).
func FieldText(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validateSorts(id uint32, sorts []SortField) error {
	for i, s := range sorts {
		if !FieldText(s.Field) {
			return fail(CodeInvalid, "document %d sort field %q", id, s.Field)
		}
		if i > 0 && sorts[i-1].Field >= s.Field {
			return orderOrDuplicate(sorts[i-1].Field == s.Field, "document %d sort field %q", id, s.Field)
		}
		switch s.Type {
		case SortTypeNumber:
			if !IsCanonicalNumber(s.Value) {
				return fail(CodeInvalid, "document %d sort %q: %q is not a canonical number", id, s.Field, s.Value)
			}
		case SortTypeString:
			if !FieldText(s.Value) {
				return fail(CodeInvalid, "document %d sort %q value", id, s.Field)
			}
		default:
			return fail(CodeInvalid, "document %d sort %q type %d", id, s.Field, s.Type)
		}
	}
	return nil
}

// Kind implements Record.
func (*DocValues) Kind() Kind { return KindDocValues }

// Validate implements Record.
func (v *DocValues) Validate() error {
	if len(v.Docs) == 0 {
		return fail(CodeInvalid, "document values without documents")
	}
	for i, d := range v.Docs {
		if i > 0 && v.Docs[i-1].DocID >= d.DocID {
			return orderOrDuplicate(v.Docs[i-1].DocID == d.DocID, "document ID %d", d.DocID)
		}
		if d.Language == "" || d.URL == "" || !isDigest(d.Fragment) {
			return fail(CodeInvalid, "document %d values", d.DocID)
		}
		if err := ValidateResultURL(d.URL); err != nil {
			return err
		}
		if d.FragStored == 0 || d.FragStored > MaxStoredSize || d.FragSize == 0 || d.FragSize > MaxDecodedSize {
			return fail(CodeSize, "document %d fragment sizes", d.DocID)
		}
		if err := validateSorts(d.DocID, d.Sorts); err != nil {
			return err
		}
	}
	return nil
}

// Fragment holds a document's display data.
type Fragment struct {
	_       struct{} `cbor:",toarray"`
	DocID   uint32
	URL     string
	Title   string
	Text    string
	Spans   []Span
	Anchors []FragmentAnchor
	Meta    []MetaField
	Filters []FragmentFilter
}

// MetaField is one metadata key and value.
type MetaField struct {
	_     struct{} `cbor:",toarray"`
	Key   string
	Value string
}

// FragmentFilter is a document's values for one filter field.
type FragmentFilter struct {
	_      struct{} `cbor:",toarray"`
	Field  string
	Values []string
}

// Span is a display token's UTF-8 byte range in Text; End is exclusive.
type Span struct {
	_     struct{} `cbor:",toarray"`
	Start uint32
	End   uint32
}

// FragmentAnchor is an element with an id, by display-token positions;
// End is exclusive.
type FragmentAnchor struct {
	_       struct{} `cbor:",toarray"`
	ID      string
	Element string
	Text    string
	Start   uint32
	End     uint32
}

// Kind implements Record.
func (*Fragment) Kind() Kind { return KindFragment }

// Validate implements Record.
func (f *Fragment) Validate() error {
	if err := ValidateResultURL(f.URL); err != nil {
		return err
	}
	n := uint32(len(f.Text))
	var prev uint32
	for i, s := range f.Spans {
		if s.Start >= s.End || s.End > n || (i > 0 && s.Start < prev) {
			return fail(CodeInvalidSpan, "span %d [%d,%d) in %d bytes", i, s.Start, s.End, n)
		}
		if !utf8.RuneStart(f.Text[s.Start]) || (s.End < n && !utf8.RuneStart(f.Text[s.End])) {
			return fail(CodeInvalidSpan, "span %d [%d,%d) splits a character", i, s.Start, s.End)
		}
		prev = s.End
	}
	ids := map[string]bool{}
	for _, a := range f.Anchors {
		if a.ID == "" || ids[a.ID] {
			return fail(CodeDuplicate, "empty or duplicate anchor %q", a.ID)
		}
		ids[a.ID] = true
		if a.Start > a.End || a.End > uint32(len(f.Spans)) {
			return fail(CodeInvalidSpan, "anchor %q positions [%d,%d) of %d", a.ID, a.Start, a.End, len(f.Spans))
		}
	}
	for i, m := range f.Meta {
		if !FieldText(m.Key) || !FieldText(m.Value) {
			return fail(CodeInvalid, "fragment %d metadata %q", f.DocID, m.Key)
		}
		if i > 0 && f.Meta[i-1].Key >= m.Key {
			return orderOrDuplicate(f.Meta[i-1].Key == m.Key, "fragment %d metadata %q", f.DocID, m.Key)
		}
	}
	for i, x := range f.Filters {
		if !FieldText(x.Field) || len(x.Values) == 0 {
			return fail(CodeInvalid, "fragment %d filter %q", f.DocID, x.Field)
		}
		if i > 0 && f.Filters[i-1].Field >= x.Field {
			return orderOrDuplicate(f.Filters[i-1].Field == x.Field, "fragment %d filter %q", f.DocID, x.Field)
		}
		for j, v := range x.Values {
			if !FieldText(v) {
				return fail(CodeInvalid, "fragment %d filter %q value", f.DocID, x.Field)
			}
			if j > 0 && x.Values[j-1] >= v {
				return orderOrDuplicate(x.Values[j-1] == v, "fragment %d filter %q value %q", f.DocID, x.Field, v)
			}
		}
	}
	return nil
}

// FilterKey is the routing key of a filter value: field, U+0000, value.
func FilterKey(field, value string) string { return field + "\x00" + value }

// FilterLeaf holds the live document memberships of a sorted range of
// filter keys.
type FilterLeaf struct {
	_           struct{} `cbor:",toarray"`
	Memberships []FilterMembership
}

// FilterMembership lists the documents with one filter value. Docs are
// deltas: the first is a document ID, later ones positive differences.
type FilterMembership struct {
	_     struct{} `cbor:",toarray"`
	Field string
	Value string
	Docs  []uint32
}

// Key returns the membership's filter key.
func (m FilterMembership) Key() string { return FilterKey(m.Field, m.Value) }

// IDs returns the membership's document IDs; Docs must be valid.
func (m FilterMembership) IDs() []uint32 {
	out := make([]uint32, len(m.Docs))
	var id uint32
	for i, d := range m.Docs {
		id += d
		out[i] = id
	}
	return out
}

// Kind implements Record.
func (*FilterLeaf) Kind() Kind { return KindFilters }

// Validate implements Record.
func (l *FilterLeaf) Validate() error {
	if len(l.Memberships) == 0 {
		return fail(CodeInvalid, "filter leaf without memberships")
	}
	for i, m := range l.Memberships {
		if !FieldText(m.Field) || !FieldText(m.Value) || len(m.Docs) == 0 {
			return fail(CodeInvalid, "filter membership %d", i)
		}
		if i > 0 {
			prev := l.Memberships[i-1].Key()
			if prev >= m.Key() {
				return orderOrDuplicate(prev == m.Key(), "filter %q value %q", m.Field, m.Value)
			}
		}
		sum := uint64(m.Docs[0])
		for _, d := range m.Docs[1:] {
			if d == 0 {
				return fail(CodeOrder, "filter %q value %q repeats a document", m.Field, m.Value)
			}
			sum += uint64(d)
		}
		if sum > math.MaxUint32 {
			return fail(CodeOverflow, "filter %q value %q document IDs", m.Field, m.Value)
		}
	}
	return nil
}

// Directory routes a sorted key or ID range to child objects.
type Directory struct {
	_       struct{} `cbor:",toarray"`
	Entries []DirEntry
}

// DirEntry covers the inclusive range [Low, High] with one child object.
// Postings use retrieval keys; document values and fragments use decimal
// IDs zero-padded to ten digits.
type DirEntry struct {
	_           struct{} `cbor:",toarray"`
	Low         string
	High        string
	Kind        Kind
	Digest      string
	StoredSize  uint32
	DecodedSize uint32
}

// Kind implements Record.
func (*Directory) Kind() Kind { return KindDirectory }

// Validate implements Record.
func (d *Directory) Validate() error {
	if len(d.Entries) == 0 {
		return fail(CodeInvalid, "directory without entries")
	}
	for i, e := range d.Entries {
		if e.Low > e.High || !e.Kind.valid() || e.Kind == KindFragment || !isDigest(e.Digest) {
			return fail(CodeInvalid, "directory entry %d", i)
		}
		if e.StoredSize == 0 || e.StoredSize > MaxStoredSize || e.DecodedSize == 0 || e.DecodedSize > MaxDecodedSize {
			return fail(CodeSize, "directory entry %d sizes", i)
		}
		if i > 0 && d.Entries[i-1].High >= e.Low {
			return fail(CodeOrder, "directory entry %d overlaps or precedes %d", i, i-1)
		}
	}
	return nil
}

// Descriptor returns the descriptor of entry e.
func (e DirEntry) Descriptor() Descriptor {
	return Descriptor{Kind: e.Kind, Digest: e.Digest, StoredSize: e.StoredSize, DecodedSize: e.DecodedSize}
}

func orderOrDuplicate(dup bool, format string, args ...any) error {
	if dup {
		return fail(CodeDuplicate, format, args...)
	}
	return fail(CodeOrder, format, args...)
}

// Distinct returns one occurrence per (document, position) in ascending
// order. Where several keys matched the same position it keeps a
// non-variant occurrence before a variant one, then the higher weight.
func Distinct(occ []Occurrence) []Occurrence {
	out := append([]Occurrence(nil), occ...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.DocID != b.DocID {
			return a.DocID < b.DocID
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		if a.Variant != b.Variant {
			return !a.Variant
		}
		return a.Weight > b.Weight
	})
	n := 0
	for i, o := range out {
		if i > 0 && o.DocID == out[n-1].DocID && o.Position == out[n-1].Position {
			continue
		}
		out[n] = o
		n++
	}
	return out[:n]
}
