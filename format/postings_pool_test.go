package format

import (
	"bytes"
	"reflect"
	"testing"
)

func postingsLayoutFixture(n int) *PostingsLeaf {
	docs := make([]DocPosting, n)
	for i := range docs {
		delta := uint32(1)
		if i == 0 {
			delta = 0
		}
		docs[i] = DocPosting{DocDelta: delta, WordCount: 8, Runs: []Run{
			{Weight: 1, Positions: []uint32{0, 1, 2}},
			{Weight: 255, Flags: OriginHeading | VariantFlag, Positions: []uint32{1, 2, 3}},
		}}
	}
	return &PostingsLeaf{Analyser: "pool-test-v1", Profile: "en", Terms: []TermPostings{
		{Key: "term", Surfaces: []string{"term"}, Docs: docs},
	}}
}

func TestPostingsDecodeAllocationGrowth(t *testing.T) {
	measure := func(n int) float64 {
		stored, d, err := Encode(postingsLayoutFixture(n))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := gunzip(stored, d.DecodedSize)
		if err != nil {
			t.Fatal(err)
		}
		return testing.AllocsPerRun(20, func() {
			// A fresh destination on every iteration also excludes reuse of
			// the previous decoded leaf from satisfying this contract.
			r := &PostingsLeaf{}
			if handled, err := decodeTyped(raw, d, r); !handled || err != nil {
				t.Fatalf("typed decode: handled=%v error=%v", handled, err)
			}
		})
	}
	low, high := measure(64), measure(512)
	// One term keeps string, Terms, Surfaces and Docs allocation counts
	// constant. The proposed layout adds two leaf-owned backing buffers,
	// independent of document/run counts. Inflation occurs outside the
	// measured region. Four allocations allow native decoder overhead
	// variation without admitting nested D + 2D growth.
	// This is an allocation-count contract, not a WASM heap-size estimate.
	if growth := high - low; growth > 4 {
		t.Fatalf("allocation growth %.0f (docs64=%.0f, docs512=%.0f), want <=4 with leaf-owned Runs/Positions buffers", growth, low, high)
	}
}

func TestPostingsDecodePoolOwnership(t *testing.T) {
	// Hand-written canonical CBOR, independent of Encode: two terms,
	// sparse document IDs (including uint32 max), mixed widths and runs.
	raw := []byte{
		0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 1,
		0x83, 0x61, 'a', 0x62, 'e', 'n', 0x82,
		0x83, 0x61, 'a', 0x82, 0x61, 'a', 0x61, 'A', 0x82,
		0x83, 0, 8, 0x82,
		0x84, 1, 0, 0, 0x83, 0, 1, 2,
		0x84, 0x18, 255, 1, 1, 0x83, 1, 2, 3,
		0x83, 0x1a, 255, 255, 255, 255, 8, 0x81,
		0x84, 0x18, 24, 0x10, 1, 0x83, 0, 2, 3,
		0x83, 0x61, 'b', 0x81, 0x61, 'b', 0x81,
		0x83, 0x19, 1, 0, 8, 0x81,
		0x84, 2, 2, 0, 0x83, 0, 1, 1,
	}
	want := &PostingsLeaf{Analyser: "a", Profile: "en", Terms: []TermPostings{
		{Key: "a", Surfaces: []string{"a", "A"}, Docs: []DocPosting{
			{DocDelta: 0, WordCount: 8, Runs: []Run{
				{Weight: 1, Positions: []uint32{0, 1, 2}},
				{Weight: 255, Flags: OriginHeading, Surface: 1, Positions: []uint32{1, 2, 3}},
			}},
			{DocDelta: 0xffffffff, WordCount: 8, Runs: []Run{
				{Weight: 24, Flags: VariantFlag, Surface: 1, Positions: []uint32{0, 2, 3}},
			}},
		}},
		{Key: "b", Surfaces: []string{"b"}, Docs: []DocPosting{
			{DocDelta: 256, WordCount: 8, Runs: []Run{
				{Weight: 2, Flags: OriginAttribute, Positions: []uint32{0, 1, 1}},
			}},
		}},
	}}
	d, stored := store(t, KindPostings, raw)
	source := bytes.Clone(stored)
	decode := func() *PostingsLeaf {
		t.Helper()
		r, err := DecodeRecord(d, stored)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r, want) {
			t.Fatalf("decoded %#v, want independently authored record %#v", r, want)
		}
		return r.(*PostingsLeaf)
	}
	first, second := decode(), decode()
	legacy, err := legacyDecodeRaw(raw, KindPostings)
	if err != nil || !reflect.DeepEqual(legacy, want) {
		t.Fatalf("legacy oracle: %v, %v", legacy, err)
	}
	for ti := range first.Terms {
		for di := range first.Terms[ti].Docs {
			doc := &first.Terms[ti].Docs[di]
			if cap(doc.Runs) != len(doc.Runs) {
				t.Fatalf("term %d doc %d Runs len/cap=%d/%d", ti, di, len(doc.Runs), cap(doc.Runs))
			}
			appended := append(doc.Runs, Run{Weight: 99})
			appended[len(doc.Runs)].Weight = 98
			for ri := range doc.Runs {
				run := &doc.Runs[ri]
				if cap(run.Positions) != len(run.Positions) {
					t.Fatalf("term %d doc %d run %d Positions len/cap=%d/%d", ti, di, ri, len(run.Positions), cap(run.Positions))
				}
				positions := append(run.Positions, 99)
				positions[len(run.Positions)] = 98
			}
		}
	}
	if !reflect.DeepEqual(first, want) {
		t.Fatal("append to a clipped window changed a neighbouring window")
	}
	// Existing-element writes must be confined to their own windows and
	// decoded leaf. Appends alone cannot detect overlapping equal windows.
	for ti := range first.Terms {
		for di := range first.Terms[ti].Docs {
			for ri := range first.Terms[ti].Docs[di].Runs {
				run := &first.Terms[ti].Docs[di].Runs[ri]
				oldWeight := run.Weight
				run.Weight = 77
				want.Terms[ti].Docs[di].Runs[ri].Weight = 77
				if !reflect.DeepEqual(first, want) {
					t.Fatal("run windows overlap")
				}
				run.Weight = oldWeight
				want.Terms[ti].Docs[di].Runs[ri].Weight = oldWeight
				old := run.Positions[0]
				run.Positions[0] = 123
				want.Terms[ti].Docs[di].Runs[ri].Positions[0] = 123
				if !reflect.DeepEqual(first, want) {
					t.Fatal("position windows overlap")
				}
				run.Positions[0] = old
				want.Terms[ti].Docs[di].Runs[ri].Positions[0] = old
			}
		}
	}
	first.Terms[0].Docs[0].Runs[0].Weight = 77
	first.Terms[0].Docs[0].Runs[0].Positions[0] = 77
	if !reflect.DeepEqual(second, want) || !bytes.Equal(stored, source) {
		t.Fatal("decoded leaves share storage or decoding changed stored bytes")
	}
	decode()
}

func TestPostingsDecodeEmptyAndNilArrays(t *testing.T) {
	for _, empty := range []bool{false, true} {
		for _, field := range []string{"terms", "surfaces", "docs", "runs", "positions"} {
			leaf := postingsLayoutFixture(1)
			switch field {
			case "terms":
				leaf.Terms = nil
				if empty {
					leaf.Terms = []TermPostings{}
				}
			case "surfaces":
				leaf.Terms[0].Surfaces = nil
				if empty {
					leaf.Terms[0].Surfaces = []string{}
				}
			case "docs":
				leaf.Terms[0].Docs = nil
				if empty {
					leaf.Terms[0].Docs = []DocPosting{}
				}
			case "runs":
				leaf.Terms[0].Docs[0].Runs = nil
				if empty {
					leaf.Terms[0].Docs[0].Runs = []Run{}
				}
			case "positions":
				leaf.Terms[0].Docs[0].Runs[0].Positions = nil
				if empty {
					leaf.Terms[0].Docs[0].Runs[0].Positions = []uint32{}
				}
			}
			// Bypass Encode validation to exercise the reader semantic gate.
			payload, err := encMode.Marshal(leaf)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encMode.Marshal(envelope{Magic: Magic, Major: Major, Kind: KindPostings, Payload: payload})
			if err != nil {
				t.Fatal(err)
			}
			d, stored := store(t, KindPostings, raw)
			for i := 0; i < 2; i++ {
				r, err := DecodeRecord(d, stored)
				if r != nil || CodeOf(err) != CodeInvalid {
					t.Fatalf("%s empty=%v: got %v, %v; want nil, invalid", field, empty, r, err)
				}
			}
		}
	}
}

func BenchmarkPostingsDecodeLayout(b *testing.B) {
	for _, tc := range []struct {
		name string
		docs int
	}{
		{"docs64", 64}, {"docs1024", 1024},
	} {
		b.Run(tc.name, func(b *testing.B) {
			stored, d, err := Encode(postingsLayoutFixture(tc.docs))
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(d.DecodedSize))
			for b.Loop() {
				r := &PostingsLeaf{}
				if err := Decode(d, stored, r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestPostingsDecodePoolFailurePrecedence(t *testing.T) {
	// A wide zero weight must lose to a later typed flags error, but win
	// over a later semantic error. These vectors do not use the encoder.
	prefix := []byte{0x85, 0x65, 116, 115, 117, 114, 105, 1, 0, 1,
		0x83, 0x61, 97, 0x62, 101, 110, 0x81,
		0x83, 0x61, 97, 0x81, 0x61, 97, 0x81,
		0x83, 0, 1, 0x81, 0x84}
	for _, tc := range []struct {
		name string
		tail []byte
		code Code
	}{
		{"malformed after wide weight", []byte{0x18, 0, 0x60, 0, 0x81, 0}, CodeMalformed},
		{"overflow after wide weight", []byte{0x18, 0, 0x19, 1, 0, 0, 0x81, 0}, CodeOverflow},
		{"canonical before invalid flags", []byte{0x18, 0, 0x18, 32, 0, 0x81, 0}, CodeNonCanonical},
		{"invalid flags", []byte{0, 0x18, 32, 0, 0x81, 0}, CodeInvalid},
		{"empty positions", []byte{0, 0, 0, 0x80}, CodeInvalid},
		{"null positions", []byte{0, 0, 0, 0xf6}, CodeMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := append(bytes.Clone(prefix), tc.tail...)
			d, stored := store(t, KindPostings, raw)
			for i := 0; i < 2; i++ {
				r, err := DecodeRecord(d, stored)
				if r != nil || CodeOf(err) != tc.code {
					t.Fatalf("got %v, %v; want nil, %s", r, err, tc.code)
				}
			}
		})
	}
}

func TestPostingsPoolLeavesPermittedEmptySlicesUnchanged(t *testing.T) {
	stored, d, err := Encode(&Fragment{URL: "u"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecodeRecord(d, stored)
	if err != nil {
		t.Fatal(err)
	}
	want := &Fragment{URL: "u", Spans: []Span{}, Anchors: []FragmentAnchor{}, Meta: []MetaField{}, Filters: []FragmentFilter{}}
	if !reflect.DeepEqual(r, want) {
		t.Fatalf("permitted empty slices changed: %#v", r)
	}
}
