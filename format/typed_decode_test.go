package format

import (
	"bytes"
	"math/rand"
	"reflect"
	"testing"
)

func TestEncodeStructuralUTF8(t *testing.T) {
	for _, r := range []Record{
		&Fragment{URL: "u", Title: string([]byte{255})},
		&PostingsLeaf{Analyser: string([]byte{255}), Profile: "en", Terms: []TermPostings{{Key: "a", Surfaces: []string{"a"}, Docs: []DocPosting{{WordCount: 1, Runs: []Run{{Positions: []uint32{0}}}}}}}},
	} {
		if _, _, err := Encode(r); CodeOf(err) != CodeMalformed {
			t.Errorf("%T: got %v, want malformed", r, err)
		}
	}
}

// These bytes are hand-written independently of the encoder.
func TestTypedBoundaries(t *testing.T) {
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 4}
	tail := []byte{0x61, 'u', 0x60, 0x60, 0x80, 0x80, 0x80, 0x80}
	for _, tc := range []struct {
		name string
		id   []byte
		code Code
	}{
		{"23", []byte{23}, ""}, {"24", []byte{0x18, 24}, ""},
		{"255", []byte{0x18, 255}, ""}, {"256", []byte{0x19, 1, 0}, ""},
		{"65535", []byte{0x19, 255, 255}, ""}, {"65536", []byte{0x1a, 0, 1, 0, 0}, ""},
		{"u32 max", []byte{0x1a, 255, 255, 255, 255}, ""},
		{"u32 overflow", []byte{0x1b, 0, 0, 0, 1, 0, 0, 0, 0}, CodeOverflow},
		{"wide zero", []byte{0x18, 0}, CodeNonCanonical},
		{"wide u16", []byte{0x1a, 0, 0, 255, 255}, CodeNonCanonical},
		{"wrong type", []byte{0x60}, CodeMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := append(bytes.Clone(prefix), 0x88)
			raw = append(raw, tc.id...)
			raw = append(raw, tail...)
			d, s := store(t, KindFragment, raw)
			r, err := DecodeRecord(d, s)
			if CodeOf(err) != tc.code || (err != nil && r != nil) {
				t.Fatalf("got %v, %v; want %s", r, err, tc.code)
			}
		})
	}
	for _, tc := range []struct {
		name string
		raw  []byte
		code Code
	}{
		{"short record", append(bytes.Clone(prefix), 0x80), CodeMalformed},
		{"long record", append(append(append(bytes.Clone(prefix), 0x89, 0), tail...), 0), CodeMalformed},
		{"wide array", append(append(append(bytes.Clone(prefix), 0x98, 8, 0), tail...)), CodeNonCanonical},
		{"wide text", append(append(bytes.Clone(prefix), 0x88, 0, 0x78, 1, 'u'), tail[2:]...), CodeNonCanonical},
		{"invalid UTF8", append(append(bytes.Clone(prefix), 0x88, 0, 0x61, 255), tail[2:]...), CodeMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, s := store(t, KindFragment, tc.raw)
			r, err := DecodeRecord(d, s)
			if CodeOf(err) != tc.code || r != nil {
				t.Fatalf("got %v, %v; want %s", r, err, tc.code)
			}
		})
	}
}

// legacyDecodeRaw retains the previous reflection/re-encoding path as a
// test oracle for error precedence and allocation measurements.
func legacyDecodeRaw(raw []byte, kind Kind) (Record, error) {
	if err := checkTypes(raw); err != nil {
		return nil, err
	}
	var env envelope
	if err := decMode.Unmarshal(raw, &env); err != nil {
		return nil, classify(err, "envelope")
	}
	if env.Magic != Magic {
		return nil, fail(CodeMalformed, "magic")
	}
	if env.Major != Major {
		return nil, fail(CodeUnsupportedMajor, "major")
	}
	if env.Kind != kind {
		return nil, fail(CodeKind, "kind")
	}
	r := NewRecord(kind)
	if err := decMode.Unmarshal(env.Payload, r); err != nil {
		return nil, classify(err, "payload")
	}
	if b, err := encMode.Marshal(env); err != nil || !bytes.Equal(b, raw) {
		return nil, fail(CodeNonCanonical, "envelope")
	}
	if b, err := encMode.Marshal(r); err != nil || !bytes.Equal(b, env.Payload) {
		return nil, fail(CodeNonCanonical, "payload")
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return r, nil
}

func typedTestRecords() []Record {
	digest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	return []Record{
		&PostingsLeaf{Analyser: "a", Profile: "en", Terms: []TermPostings{{Key: "a", Surfaces: []string{"a"}, Docs: []DocPosting{{WordCount: 1, Runs: []Run{{Weight: 255, Positions: []uint32{0}}}}}}}},
		&Directory{Entries: []DirEntry{{Low: "a", High: "b", Kind: KindPostings, Digest: digest, StoredSize: 1, DecodedSize: 1}}},
		&DocValues{Docs: []DocValue{{Language: "en", URL: "u", Fragment: digest, FragStored: 1, FragSize: 1, Sorts: []SortField{{Field: "s", Type: SortTypeString, Value: "v"}}}}},
		&Fragment{URL: "u", Title: "t", Text: "a", Spans: []Span{{End: 1}}, Anchors: []FragmentAnchor{{ID: "a", Element: "p", Text: "a", End: 1}}, Meta: []MetaField{{Key: "m", Value: "v"}}, Filters: []FragmentFilter{{Field: "f", Values: []string{"v"}}}},
		&FilterLeaf{Memberships: []FilterMembership{{Field: "f", Value: "v", Docs: []uint32{0}}}},
	}
}

func TestTypedLegacyPrecedence(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	for _, rec := range typedTestRecords() {
		payload, _ := encMode.Marshal(rec)
		raw, _ := encMode.Marshal(envelope{Magic: Magic, Major: Major, Kind: rec.Kind(), Payload: payload})
		// Mutations include valid but wrong types, array lengths, widths and UTF-8.
		for i := 0; i < 3000; i++ {
			b := bytes.Clone(raw)
			if i > 0 {
				for j := 0; j < 1+i%3; j++ {
					b[rng.Intn(len(b))] = byte(rng.Intn(256))
				}
			}
			want, we := legacyDecodeRaw(b, rec.Kind())
			got := NewRecord(rec.Kind())
			ge := checkTypes(b)
			if ge == nil {
				_, ge = decodeTyped(b, Descriptor{Kind: rec.Kind()}, got)
			}
			if CodeOf(ge) != CodeOf(we) {
				t.Fatalf("kind %d mutation %d: % x: typed %v legacy %v", rec.Kind(), i, b, ge, we)
			}
			if ge == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("kind %d decoded records differ", rec.Kind())
			}
		}
	}
}

func BenchmarkTypedDecode(b *testing.B) {
	for _, rec := range typedTestRecords() {
		payload, _ := encMode.Marshal(rec)
		raw, _ := encMode.Marshal(envelope{Magic: Magic, Major: Major, Kind: rec.Kind(), Payload: payload})
		for _, direct := range []bool{false, true} {
			name := "legacy"
			if direct {
				name = "typed"
			}
			b.Run(string(rune('0'+rec.Kind()))+"/"+name, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if direct {
						r := NewRecord(rec.Kind())
						err := checkTypes(raw)
						if err == nil {
							_, err = decodeTyped(raw, Descriptor{Kind: rec.Kind()}, r)
						}
						if err != nil {
							b.Fatal(err)
						}
					} else {
						if _, err := legacyDecodeRaw(raw, rec.Kind()); err != nil {
							b.Fatal(err)
						}
					}
				}
			})
		}
	}
}

func TestTypedLengthBoundaries(t *testing.T) {
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 4, 0x88, 0, 0x61, 'u'}
	for _, tc := range []struct {
		n    int
		head []byte
	}{
		{23, []byte{0x77}}, {24, []byte{0x78, 24}}, {255, []byte{0x78, 255}},
		{256, []byte{0x79, 1, 0}}, {65535, []byte{0x79, 255, 255}}, {65536, []byte{0x7a, 0, 1, 0, 0}},
	} {
		raw := append(bytes.Clone(prefix), tc.head...)
		raw = append(raw, bytes.Repeat([]byte{'a'}, tc.n)...)
		raw = append(raw, 0x60, 0x80, 0x80, 0x80, 0x80)
		d, s := store(t, KindFragment, raw)
		r, err := DecodeRecord(d, s)
		if err != nil || len(r.(*Fragment).Title) != tc.n {
			t.Fatalf("text length %d: %v", tc.n, err)
		}
	}
	for _, tc := range []struct {
		n    int
		head []byte
	}{
		{23, []byte{0x97}}, {24, []byte{0x98, 24}}, {255, []byte{0x98, 255}}, {256, []byte{0x99, 1, 0}},
	} {
		raw := append(bytes.Clone(prefix), 0x60)
		raw = append(raw, tc.head...)
		raw = append(raw, bytes.Repeat([]byte{0x62, 'a', ' '}, tc.n)...)
		raw = append(raw, 0x80, 0x80, 0x80, 0x80)
		// Here the array is deliberately in a text field: canonical heads must
		// not hide a layout failure.
		d, s := store(t, KindFragment, raw)
		r, err := DecodeRecord(d, s)
		if CodeOf(err) != CodeMalformed || r != nil {
			t.Fatalf("array length %d: %v", tc.n, err)
		}
		// Move the array into spans and provide independent [start,end] pairs.
		raw = append(bytes.Clone(prefix), 0x60, 0x78, byte(tc.n*2))
		if tc.n*2 > 255 {
			raw = append(bytes.Clone(prefix), 0x60, 0x79, byte(tc.n*2>>8), byte(tc.n*2))
		}
		raw = append(raw, bytes.Repeat([]byte{'a', ' '}, tc.n)...)
		raw = append(raw, tc.head...)
		for i := 0; i < tc.n; i++ {
			raw = append(raw, 0x82)
			for _, v := range []int{i * 2, i*2 + 1} {
				if v < 24 {
					raw = append(raw, byte(v))
				} else if v < 256 {
					raw = append(raw, 0x18, byte(v))
				} else {
					raw = append(raw, 0x19, byte(v>>8), byte(v))
				}
			}
		}
		raw = append(raw, 0x80, 0x80, 0x80)
		d, s = store(t, KindFragment, raw)
		r, err = DecodeRecord(d, s)
		if err != nil || len(r.(*Fragment).Spans) != tc.n {
			t.Fatalf("spans length %d: %v", tc.n, err)
		}
	}
}

func TestTypedIndependentPrecedence(t *testing.T) {
	// Valid nested postings except for the selected weight/flags head.
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 1, 0x83, 0x61, 'a', 0x62, 'e', 'n', 0x81, 0x83, 0x61, 'a', 0x81, 0x61, 'a', 0x81, 0x83, 0, 1, 0x81, 0x84}
	for _, tc := range []struct {
		head []byte
		code Code
	}{
		{[]byte{0x18, 255, 0}, ""}, {[]byte{0x19, 1, 0, 0}, CodeOverflow},
		{[]byte{0, 0x19, 1, 0}, CodeOverflow}, {[]byte{0x18, 0, 0x18, 255}, CodeNonCanonical},
	} {
		raw := append(bytes.Clone(prefix), tc.head...)
		raw = append(raw, 0, 0x81, 0)
		d, s := store(t, KindPostings, raw)
		r, err := DecodeRecord(d, s)
		if CodeOf(err) != tc.code || (err != nil && r != nil) {
			t.Fatalf("% x: %v", tc.head, err)
		}
	}
	base := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 4, 0x88, 0, 0x61, 'u', 0x60, 0x60, 0x80, 0x80, 0x80, 0x80}
	for _, tc := range []struct {
		at    int
		value byte
		code  Code
	}{
		{2, 'x', CodeMalformed}, {7, 2, CodeUnsupportedMajor}, {9, 3, CodeKind},
	} {
		raw := bytes.Clone(base)
		raw[tc.at] = tc.value
		raw[13] = 255 // Payload UTF-8 failure loses to envelope identity.
		d, s := store(t, KindFragment, raw)
		r, err := DecodeRecord(d, s)
		if CodeOf(err) != tc.code || r != nil {
			t.Fatalf("offset %d: %v", tc.at, err)
		}
	}
}

func TestEncodeArrayLimit(t *testing.T) {
	positions := make([]uint32, maxArrayLength+1)
	for i := 1; i < len(positions); i++ {
		positions[i] = 1
	}
	r := &PostingsLeaf{Analyser: "a", Profile: "en", Terms: []TermPostings{{Key: "a", Surfaces: []string{"a"}, Docs: []DocPosting{{WordCount: uint32(len(positions)), Runs: []Run{{Positions: positions}}}}}}}
	if _, _, err := Encode(r); CodeOf(err) != CodeSize {
		t.Fatalf("got %v, want size_limit", err)
	}
}
