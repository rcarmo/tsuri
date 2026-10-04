package format

import "unicode/utf8"

// typedCursor reads only structurally checked CBOR. Errors are sticky so the
// first field failure precedes canonical and semantic validation.
type typedCursor struct {
	raw          []byte
	at           int
	err          error
	nonCanonical bool
}

func (c *typedCursor) head(want byte) uint64 {
	if c.err != nil {
		return 0
	}
	b := c.raw[c.at]
	c.at++
	info := b & 31
	n := uint64(info)
	if info >= 24 {
		width := 1 << (info - 24)
		n = 0
		for _, b := range c.raw[c.at : c.at+width] {
			n = n<<8 | uint64(b)
		}
		c.at += width
		if n < 24 || (width > 1 && n <= 255) || (width > 2 && n <= 65535) || (width > 4 && n <= 0xffffffff) {
			c.nonCanonical = true
		}
	}
	if b>>5 != want {
		c.err = fail(CodeMalformed, "unexpected CBOR type at byte %d", c.at-1)
		return 0
	}
	return n
}

func (c *typedCursor) array(size int) int {
	n := c.head(4)
	if c.err != nil {
		return 0
	}
	if size >= 0 && n != uint64(size) {
		c.err = fail(CodeMalformed, "array length %d, expected %d", n, size)
		return 0
	}
	return int(n)
}

func (c *typedCursor) text() string {
	n := c.head(3)
	if c.err != nil {
		return ""
	}
	b := c.raw[c.at : c.at+int(n)]
	c.at += int(n)
	if !utf8.Valid(b) {
		c.err = fail(CodeMalformed, "invalid UTF-8 text")
		return ""
	}
	return string(b)
}

func (c *typedCursor) unsigned(bits uint) uint64 {
	n := c.head(0)
	if c.err == nil && n > (uint64(1)<<bits)-1 {
		c.err = fail(CodeOverflow, "integer %d exceeds u%d", n, bits)
	}
	return n
}

func (c *typedCursor) strings() []string {
	n := c.array(-1)
	if c.err != nil {
		return nil
	}
	out := make([]string, n)
	for i := range out {
		out[i] = c.text()
	}
	return out
}

func (c *typedCursor) integers() []uint32 {
	n := c.array(-1)
	if c.err != nil {
		return nil
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = uint32(c.unsigned(32))
	}
	return out
}

// decodeTyped keeps envelope field errors ahead of identity checks, payload
// field errors ahead of canonical checks, and canonical checks ahead of rules.
// The bool is false for caller-defined Record implementations.
func decodeTyped(raw []byte, d Descriptor, r Record) (bool, error) {
	switch r.(type) {
	case *PostingsLeaf, *Directory, *DocValues, *Fragment, *FilterLeaf, *QueryValues, *FragmentRefs, *SortValues:
	default:
		return false, nil
	}
	c := typedCursor{raw: raw}
	c.array(5)
	magic := c.text()
	major := c.unsigned(32)
	c.unsigned(32) // Minor revisions do not change known layouts.
	kind := Kind(c.unsigned(8))
	if c.err != nil {
		return true, c.err
	}
	if magic != Magic {
		return true, fail(CodeMalformed, "magic %q", magic)
	}
	if major != Major {
		return true, fail(CodeUnsupportedMajor, "format major %d, supported %d", major, Major)
	}
	if kind != d.Kind {
		return true, fail(CodeKind, "object kind %d, descriptor %d", kind, d.Kind)
	}
	switch v := r.(type) {
	case *PostingsLeaf:
		*v = c.readPostingsLeaf()
	case *Directory:
		*v = c.readDirectory()
	case *DocValues:
		*v = c.readDocValues()
	case *Fragment:
		*v = c.readFragment()
	case *FilterLeaf:
		*v = c.readFilterLeaf()
	case *QueryValues:
		*v = c.readQueryValues()
	case *FragmentRefs:
		*v = c.readFragmentRefs()
	case *SortValues:
		*v = c.readSortValues()
	}
	if c.err != nil {
		return true, c.err
	}
	if c.nonCanonical {
		return true, fail(CodeNonCanonical, "envelope or payload is not in canonical encoding")
	}
	return true, r.Validate()
}

func (c *typedCursor) readPostingsLeaf() (v PostingsLeaf) {
	c.array(3)
	if c.err != nil {
		return
	}
	v.Analyser = c.text()
	v.Profile = c.text()
	if c.err != nil {
		return
	}
	nTerms := c.array(-1)
	if c.err != nil {
		return
	}
	v.Terms = make([]TermPostings, nTerms)
	for i := range v.Terms {
		v.Terms[i] = c.readTermPostings()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readTermPostings() (v TermPostings) {
	c.array(3)
	if c.err != nil {
		return
	}
	v.Key = c.text()
	v.Surfaces = c.strings()
	if c.err != nil {
		return
	}
	nDocs := c.array(-1)
	if c.err != nil {
		return
	}
	v.Docs = make([]DocPosting, nDocs)
	for i := range v.Docs {
		v.Docs[i] = c.readDocPosting()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readDocPosting() (v DocPosting) {
	c.array(3)
	if c.err != nil {
		return
	}
	v.DocDelta = uint32(c.unsigned(32))
	v.WordCount = uint32(c.unsigned(32))
	if c.err != nil {
		return
	}
	nRuns := c.array(-1)
	if c.err != nil {
		return
	}
	v.Runs = make([]Run, nRuns)
	for i := range v.Runs {
		v.Runs[i] = c.readRun()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readRun() (v Run) {
	c.array(4)
	if c.err != nil {
		return
	}
	v.Weight = uint8(c.unsigned(8))
	v.Flags = uint8(c.unsigned(8))
	v.Surface = uint32(c.unsigned(32))
	v.Positions = c.integers()
	return
}

func (c *typedCursor) readDirectory() (v Directory) {
	c.array(1)
	if c.err != nil {
		return
	}
	nEntries := c.array(-1)
	if c.err != nil {
		return
	}
	v.Entries = make([]DirEntry, nEntries)
	for i := range v.Entries {
		v.Entries[i] = c.readDirEntry()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readDirEntry() (v DirEntry) {
	c.array(6)
	if c.err != nil {
		return
	}
	v.Low = c.text()
	v.High = c.text()
	v.Kind = Kind(c.unsigned(8))
	v.Digest = c.text()
	v.StoredSize = uint32(c.unsigned(32))
	v.DecodedSize = uint32(c.unsigned(32))
	return
}

func (c *typedCursor) readDocValues() (v DocValues) {
	c.array(1)
	if c.err != nil {
		return
	}
	nDocs := c.array(-1)
	if c.err != nil {
		return
	}
	v.Docs = make([]DocValue, nDocs)
	for i := range v.Docs {
		v.Docs[i] = c.readDocValue()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readDocValue() (v DocValue) {
	c.array(8)
	if c.err != nil {
		return
	}
	v.DocID = uint32(c.unsigned(32))
	v.Language = c.text()
	v.URL = c.text()
	v.WordCount = uint32(c.unsigned(32))
	v.Fragment = c.text()
	v.FragStored = uint32(c.unsigned(32))
	v.FragSize = uint32(c.unsigned(32))
	if c.err != nil {
		return
	}
	nSorts := c.array(-1)
	if c.err != nil {
		return
	}
	v.Sorts = make([]SortField, nSorts)
	for i := range v.Sorts {
		v.Sorts[i] = c.readSortField()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readSortField() (v SortField) {
	c.array(3)
	if c.err != nil {
		return
	}
	v.Field = c.text()
	v.Type = uint8(c.unsigned(8))
	v.Value = c.text()
	return
}

func (c *typedCursor) readFragment() (v Fragment) {
	c.array(8)
	if c.err != nil {
		return
	}
	v.DocID = uint32(c.unsigned(32))
	v.URL = c.text()
	v.Title = c.text()
	v.Text = c.text()
	if c.err != nil {
		return
	}
	nSpans := c.array(-1)
	if c.err != nil {
		return
	}
	v.Spans = make([]Span, nSpans)
	for i := range v.Spans {
		v.Spans[i] = c.readSpan()
		if c.err != nil {
			return
		}
	}
	if c.err != nil {
		return
	}
	nAnchors := c.array(-1)
	if c.err != nil {
		return
	}
	v.Anchors = make([]FragmentAnchor, nAnchors)
	for i := range v.Anchors {
		v.Anchors[i] = c.readFragmentAnchor()
		if c.err != nil {
			return
		}
	}
	if c.err != nil {
		return
	}
	nMeta := c.array(-1)
	if c.err != nil {
		return
	}
	v.Meta = make([]MetaField, nMeta)
	for i := range v.Meta {
		v.Meta[i] = c.readMetaField()
		if c.err != nil {
			return
		}
	}
	if c.err != nil {
		return
	}
	nFilters := c.array(-1)
	if c.err != nil {
		return
	}
	v.Filters = make([]FragmentFilter, nFilters)
	for i := range v.Filters {
		v.Filters[i] = c.readFragmentFilter()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readSpan() (v Span) {
	c.array(2)
	if c.err != nil {
		return
	}
	v.Start = uint32(c.unsigned(32))
	v.End = uint32(c.unsigned(32))
	return
}

func (c *typedCursor) readFragmentAnchor() (v FragmentAnchor) {
	c.array(5)
	if c.err != nil {
		return
	}
	v.ID = c.text()
	v.Element = c.text()
	v.Text = c.text()
	v.Start = uint32(c.unsigned(32))
	v.End = uint32(c.unsigned(32))
	return
}

func (c *typedCursor) readMetaField() (v MetaField) {
	c.array(2)
	if c.err != nil {
		return
	}
	v.Key = c.text()
	v.Value = c.text()
	return
}

func (c *typedCursor) readFragmentFilter() (v FragmentFilter) {
	c.array(2)
	if c.err != nil {
		return
	}
	v.Field = c.text()
	v.Values = c.strings()
	return
}

func (c *typedCursor) readFilterLeaf() (v FilterLeaf) {
	c.array(1)
	if c.err != nil {
		return
	}
	nMemberships := c.array(-1)
	if c.err != nil {
		return
	}
	v.Memberships = make([]FilterMembership, nMemberships)
	for i := range v.Memberships {
		v.Memberships[i] = c.readFilterMembership()
		if c.err != nil {
			return
		}
	}
	return
}

func (c *typedCursor) readFilterMembership() (v FilterMembership) {
	c.array(3)
	if c.err != nil {
		return
	}
	v.Field = c.text()
	v.Value = c.text()
	v.Docs = c.integers()
	return
}

func (c *typedCursor) readQueryValues() (v QueryValues) {
	c.array(4)
	if c.err != nil {
		return
	}
	v.Profile = c.text()
	v.Docs = c.integers()
	v.URLs = c.strings()
	v.WordCounts = c.integers()
	return
}

func (c *typedCursor) readFragmentRefs() (v FragmentRefs) {
	c.array(5)
	if c.err != nil {
		return
	}
	v.Profile = c.text()
	v.Docs = c.integers()
	v.Digests = c.strings()
	v.StoredSizes = c.integers()
	v.DecodedSizes = c.integers()
	return
}

func (c *typedCursor) readSortValues() (v SortValues) {
	c.array(5)
	if c.err != nil {
		return
	}
	v.Profile = c.text()
	v.Field = c.text()
	v.Type = uint8(c.unsigned(8))
	v.Docs = c.integers()
	v.Values = c.strings()
	return
}
