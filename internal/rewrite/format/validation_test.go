package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func loadGood(t *testing.T, name string) Record {
	t.Helper()
	for _, g := range goldens(t) {
		if g.Name == name {
			r, e := DecodeRecord(fixture(t, g), g.Descriptor, g.Context)
			if e != nil {
				t.Fatal(e)
			}
			return r
		}
	}
	t.Fatal("no fixture", name)
	return nil
}
func unchecked(t *testing.T, r Record) ([]byte, Descriptor) {
	t.Helper()
	raw, e := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), r.Kind(), r})
	if e != nil {
		t.Fatal(e)
	}
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, e = w.Write(raw); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(b.Bytes())
	return b.Bytes(), Descriptor{Kind: r.Kind(), Digest: Digest(hex.EncodeToString(h[:])), StoredSize: uint32(b.Len()), DecodedSize: uint32(len(raw))}
}
func TestSC025ValidationMatrix(t *testing.T) {
	cases := []struct {
		name, source string
		edit         func(Record)
		code         Code
	}{
		{"anchor duplicate", "fragment", func(r Record) { v := r.(*Fragment); v.Anchors = append(v.Anchors, v.Anchors[0]) }, CodeDuplicate},
		{"anchor outside", "fragment", func(r Record) { r.(*Fragment).Anchors[0].End = 99 }, CodeInvalidSpan},
		{"overlapping spans", "fragment", func(r Record) { r.(*Fragment).Spans[1].Start = 3 }, CodeInvalidSpan},
		{"empty span", "fragment", func(r Record) { r.(*Fragment).Spans[0].End = 0 }, CodeInvalidSpan},
		{"reversed metadata", "fragment", func(r Record) { r.(*Fragment).Meta = []Meta{{Key: "z", Value: "a"}, {Key: "a", Value: "b"}} }, CodeOrder},
		{"NUL metadata value", "fragment", func(r Record) { r.(*Fragment).Meta[0].Value = "a\x00b" }, CodeInvalid},
		{"empty filter value", "fragment", func(r Record) { r.(*Fragment).Filters[0].Values[0] = "" }, CodeInvalid},
		{"duplicate filter field", "fragment", func(r Record) { v := r.(*Fragment); v.Filters = append(v.Filters, v.Filters[0]) }, CodeDuplicate},
		{"duplicate filter value", "fragment", func(r Record) { r.(*Fragment).Filters[0].Values = []string{"fish", "fish"} }, CodeDuplicate},
		{"unordered filter value", "fragment", func(r Record) { r.(*Fragment).Filters[0].Values = []string{"water", "fish"} }, CodeOrder},
		{"run order", "posting-chunk", func(r Record) { v := r.(*PostingChunk); v.Postings[0].Runs[0].Weight = 25 }, CodeOrder},
		{"duplicate run", "posting-chunk", func(r Record) { v := r.(*PostingChunk); v.Postings[0].Runs[1] = v.Postings[0].Runs[0] }, CodeDuplicate},
		{"invalid origin", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Runs[0].Flags = 3 }, CodeInvalid},
		{"invalid kind flags", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Runs[0].Flags = 12 }, CodeInvalid},
		{"empty run", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Runs[0].Positions = nil }, CodeInvalid},
		{"no runs", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Runs = nil }, CodeInvalid},
		{"position overflow", "posting-chunk", func(r Record) {
			p := &r.(*PostingChunk).Postings[0]
			p.WordCount = ^uint32(0)
			p.Runs[0].Positions = []uint32{1, ^uint32(0)}
		}, CodeOverflow},
		{"surface range", "term-leaf", func(r Record) { r.(*TermLeaf).Terms[0].Body.Postings[0].Runs[0].Surface = 3 }, CodeInvalid},
		{"chunk surface range", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[1].Runs[0].Surface = 1 }, CodeInvalid},
		{"missing surfaces", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[1].Surfaces = nil }, CodeInvalid},
		{"empty surface", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[1].Surfaces[0] = "" }, CodeInvalid},
		{"NUL surface", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[1].Surfaces[0] = "a\x00b" }, CodeInvalid},
		{"unordered surfaces", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Surfaces[0] = "z" }, CodeOrder},
		{"duplicate surfaces", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[0].Surfaces[0] = "mão" }, CodeDuplicate},
		{"unused surface", "posting-chunk", func(r Record) { r.(*PostingChunk).Postings[1].Surfaces = []string{"mãos", "z"} }, CodeInvalid},
		{"term root role", "term-chunked", func(r Record) { r.(*TermLeaf).Terms[0].Body.Root.Role = RoleMembers }, CodeInvalid},
		{"term root count", "term-chunked", func(r Record) { r.(*TermLeaf).Terms[0].DF = 9 }, CodeInvalid},
		{"membership root count", "filter-chunked", func(r Record) { r.(*FilterLeaf).Memberships[0].Count = 9 }, CodeInvalid},
		{"stats body title", "stats-leaf", func(r Record) { r.(*StatsLeaf).Rows[0].Fields[1].Field = 2 }, CodeInvalid},
		{"stats duplicate field", "stats-leaf", func(r Record) { v := r.(*StatsLeaf); v.Rows[0].Fields = append(v.Rows[0].Fields, FieldWords{Field: 1}) }, CodeDuplicate},
		{"values descriptor kind", "values-leaf", func(r Record) { r.(*ValuesLeaf).Rows[0].Fragment.Kind = KindNode }, CodeDescriptor},
		{"sort NaN", "sort-leaf", func(r Record) { r.(*SortLeaf).Rows[0].Value = "NaN" }, CodeInvalid},
		{"sort negative zero", "sort-leaf", func(r Record) { r.(*SortLeaf).Rows[0].Value = "-0" }, CodeInvalid},
		{"sort infinity", "sort-leaf", func(r Record) { r.(*SortLeaf).Rows[0].Value = "+Inf" }, CodeInvalid},
		{"sort type", "sort-leaf", func(r Record) { r.(*SortLeaf).Type = 2 }, CodeInvalid},
		{"empty node", "node", func(r Record) { r.(*Node).Entries = nil }, CodeInvalid},
		{"node zero level", "node", func(r Record) { r.(*Node).Level = 0 }, CodeInvalid},
		{"node key type", "node", func(r Record) { r.(*Node).Entries[0].Low = IDKey(3) }, CodeInvalid},
		{"node reversed range", "node", func(r Record) { r.(*Node).Entries[0].Low = TextKey("z") }, CodeOrder},
		{"node zero count", "node", func(r Record) { r.(*Node).Entries[0].Count = 0 }, CodeInvalid},
		{"node unexpected aggregate", "node", func(r Record) { r.(*Node).Entries[0].Aggregate = []uint64{1} }, CodeInvalid},
		{"manifest fields", "manifest", func(r Record) { r.(*Manifest).Profiles[0].Fields[0].Name = "title" }, CodeInvalid},
		{"manifest document total", "manifest", func(r Record) { r.(*Manifest).Profiles[0].Documents = 3 }, CodeInvalid},
		{"manifest root role", "manifest", func(r Record) { r.(*Manifest).Profiles[0].Values.Role = RoleStats }, CodeInvalid},
		{"private doc sort", "doc-leaf", func(r Record) { r.(*DocLeaf).Docs[0].Sorts[0].Value = "3.0" }, CodeInvalid},
		{"duplicate source key", "key-leaf", func(r Record) { v := r.(*KeyLeaf); v.Rows[1].SourceKey = v.Rows[0].SourceKey }, CodeDuplicate},
		{"unordered source key", "key-leaf", func(r Record) { r.(*KeyLeaf).Rows[0].SourceKey = "z" }, CodeOrder},
		{"interval no ranges", "interval-leaf", func(r Record) { r.(*IntervalLeaf).Rows[0].Intervals = nil }, CodeInvalid},
		{"interval open before last", "interval-leaf", func(r Record) { r.(*IntervalLeaf).Rows[0].Intervals[0].Released = 0 }, CodeOrder},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			r := loadGood(t, tt.source)
			tt.edit(r)
			if _, _, e := Encode(r); CodeOf(e) != tt.code {
				t.Fatalf("encode want %s got %v", tt.code, e)
			}
			stored, d := unchecked(t, r)
			got, e := DecodeRecord(stored, d, Context{Private: true})
			if got != nil || CodeOf(e) != tt.code {
				t.Fatalf("decode want %s and nil got %v %v", tt.code, got, e)
			}
		})
	}
}
func TestSC025ContextOnlyChecksPresentFields(t *testing.T) {
	r := loadGood(t, "node")
	b, d, e := Encode(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodeRecord(b, d, Context{Analyser: Analyser, Profile: "pt", Field: "body", Key: "ma"}); e != nil {
		t.Fatal(e)
	}
}
func TestSC025FailedPayloadDiscardsReader(t *testing.T) {
	for len(idleReader) > 0 {
		<-idleReader
	}
	for _, g := range goldens(t) {
		if g.Name == "invalid-span" {
			if _, e := DecodeRecord(fixture(t, g), g.Descriptor, g.Context); CodeOf(e) != CodeInvalidSpan {
				t.Fatal(e)
			}
			if len(idleReader) != 0 {
				t.Fatal("failed decode cached reader")
			}
			return
		}
	}
	t.Fatal("missing fixture")
}
func FuzzDecodeRecord(f *testing.F) {
	b, e := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), KindFragment, Fragment{URL: "/"}})
	if e != nil {
		f.Fatal(e)
	}
	f.Add(b)
	f.Add([]byte{0x80})
	f.Add([]byte{0xf6})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > MaxDecodedSize {
			return
		}
		var out bytes.Buffer
		w := gzip.NewWriter(&out)
		_, _ = w.Write(raw)
		_ = w.Close()
		h := sha256.Sum256(out.Bytes())
		d := Descriptor{Kind: KindFragment, Digest: Digest(hex.EncodeToString(h[:])), StoredSize: uint32(out.Len()), DecodedSize: uint32(len(raw))}
		r, e := DecodeRecord(out.Bytes(), d, Context{})
		if e != nil {
			if r != nil || CodeOf(e) == "" {
				t.Fatalf("untyped or record-bearing error: %v %v", r, e)
			}
			return
		}
		canonical, e := CanonicalCBOR(r)
		if e != nil || !bytes.Equal(canonical, raw) {
			t.Fatalf("accepted noncanonical record: %v", e)
		}
	})
}
func TestSC025URLRules(t *testing.T) {
	for _, s := range []string{"/", "relative/page?x=1#anchor", "https://example.com/", "http://[::1]:8080/x"} {
		if e := resultURL(s); e != nil {
			t.Errorf("%q %v", s, e)
		}
	}
	for _, s := range []string{"", "//example.com/x", "https:/missing", "https://user:pw@example.com/", "mailto:x@y", "/bad\tpath", "/bad\npath", "/bad\\path", strings.Repeat(" ", 3)} {
		if CodeOf(resultURL(s)) != CodeInvalid {
			t.Errorf("accepted %q", s)
		}
	}
}
