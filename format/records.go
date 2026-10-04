package format

import (
	"sort"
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
		if d.FragStored == 0 || d.FragStored > MaxStoredSize || d.FragSize == 0 || d.FragSize > MaxDecodedSize {
			return fail(CodeSize, "document %d fragment sizes", d.DocID)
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
	if f.URL == "" {
		return fail(CodeInvalid, "fragment %d without URL", f.DocID)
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
