package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"reflect"
	"testing"
)

// The oracle converts schema values to untyped CBOR arrays before calling the
// independent generic encoder. It cannot dispatch to production custom methods.
func oracleValue(v reflect.Value) any {
	if v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		return oracleValue(v.Elem())
	}
	if v.Type() == reflect.TypeOf(Digest("")) {
		b, err := hex.DecodeString(v.String())
		if err != nil {
			panic(err)
		}
		return b
	}
	if v.Type() == reflect.TypeOf(Key{}) {
		k := v.Interface().(Key)
		switch k.Type {
		case TextKeyType:
			return k.Text
		case IDKeyType:
			return k.ID
		case DigestKeyType:
			b, _ := hex.DecodeString(string(k.Digest))
			return b
		}
	}
	if v.Type() == reflect.TypeOf(PostingBody{}) {
		b := v.Interface().(PostingBody)
		if b.Chunked {
			return []any{uint8(1), oracleValue(reflect.ValueOf(b.Root)), oracleValue(reflect.ValueOf(b.SummaryDocs)), oracleValue(reflect.ValueOf(b.SummaryPrimary)), oracleValue(reflect.ValueOf(b.SummaryVariant))}
		}
		return []any{uint8(0), oracleValue(reflect.ValueOf(b.Postings))}
	}
	if v.Type() == reflect.TypeOf(MemberBody{}) {
		b := v.Interface().(MemberBody)
		if b.Chunked {
			return []any{uint8(1), oracleValue(reflect.ValueOf(b.Root))}
		}
		return []any{uint8(0), oracleValue(reflect.ValueOf(b.Docs))}
	}
	if v.Type() == reflect.TypeOf(SpanList(nil)) {
		s := v.Interface().(SpanList)
		gaps := make([]any, len(s))
		lens := make([]any, len(s))
		var prevEnd uint32
		for i, sp := range s {
			gaps[i] = uint64(sp.Start - prevEnd)
			lens[i] = uint64(sp.End - sp.Start)
			prevEnd = sp.End
		}
		return []any{gaps, lens}
	}
	if v.Type() == reflect.TypeOf(TermList(nil)) {
		tl := v.Interface().(TermList)
		rows := make([]any, len(tl))
		prevKey := ""
		for i, t := range tl {
			sh := 0
			lim := min(len(prevKey), min(len(t.Key), 255))
			for sh < lim && prevKey[sh] == t.Key[sh] {
				sh++
			}
			for sh > 0 && ((sh < len(t.Key) && (t.Key[sh]&0xc0) == 0x80) || (sh < len(prevKey) && (prevKey[sh]&0xc0) == 0x80)) {
				sh--
			}
			surfs := make([]any, len(t.Surfaces))
			for j, sf := range t.Surfaces {
				surfs[j] = sf
			}
			rows[i] = []any{uint8(sh), t.Key[sh:], t.Field, t.DF, surfs, oracleValue(reflect.ValueOf(t.Body))}
			prevKey = t.Key
		}
		return rows
	}
	switch v.Kind() {
	case reflect.Struct:
		rows := []any{}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).Name != "_" {
				rows = append(rows, oracleValue(v.Field(i)))
			}
		}
		return rows
	case reflect.Slice, reflect.Array:
		rows := make([]any, v.Len())
		for i := range rows {
			rows[i] = oracleValue(v.Index(i))
		}
		return rows
	case reflect.String:
		return v.String()
	case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint()
	}
	panic(fmt.Sprintf("unsupported oracle value %s", v.Type()))
}

func TestTypedCodecIndependentArrays(t *testing.T) {
	for _, g := range goldens(t) {
		if g.Code != "" {
			continue
		}
		t.Run(g.Name, func(t *testing.T) {
			record, err := DecodeRecord(fixture(t, g), g.Descriptor, g.Context)
			if err != nil {
				t.Fatal(err)
			}
			want, err := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), uint64(record.Kind()), oracleValue(reflect.ValueOf(record))})
			if err != nil {
				t.Fatal(err)
			}
			got, err := CanonicalCBOR(record)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("independent array encoding differs: %v", err)
			}
			for _, value := range []any{record, recordValue(record)} {
				payload, err := MarshalValue(value)
				if err != nil {
					t.Fatal(err)
				}
				size, err := CBORSize(value)
				if err != nil || size != len(payload) || cap(payload) != len(payload) {
					t.Fatal("value did not own an exact buffer", err)
				}
			}
		})
	}
}

func TestMalformedSchemaDoesNotAllocateClaimedRows(t *testing.T) {
	raw, err := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), KindTermLeaf, []any{Analyser, "en", make([]uint32, 50000)}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err = w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	stored := out.Bytes()
	sum := sha256.Sum256(stored)
	d := Descriptor{Kind: KindTermLeaf, Digest: Digest(hex.EncodeToString(sum[:])), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			r, err := DecodeRecord(stored, d, Context{})
			if r != nil || CodeOf(err) != CodeMalformed {
				b.Fatalf("bad shape accepted: %v", err)
			}
		}
	})
	t.Logf("malformed schema %d bytes/op", measured.AllocedBytesPerOp())
	if measured.AllocedBytesPerOp() > 256<<10 {
		t.Fatal("untrusted rows allocated before schema preflight")
	}
}

func TestPostingSizeDoesNotAllocate(t *testing.T) {
	row := Posting{DocDelta: 7, Runs: []Run{{Weight: 24, Positions: []uint32{0, 2}}}}
	want, err := MarshalValue(row)
	if err != nil {
		t.Fatal(err)
	}
	n := testing.AllocsPerRun(30, func() {
		size, err := row.CBORSize()
		if err != nil || size != len(want) {
			t.Fatal("size differs", err)
		}
	})
	if n != 0 {
		t.Fatalf("posting size allocates %.0f times", n)
	}
}

// Reader mutations use small valid records as seeds and enforce the independent
// canonical bytes for every successful decode. Malformed input must never panic.
func FuzzTypedRecordWire(f *testing.F) {
	for _, record := range []Record{Fragment{URL: "/a", Text: "café"}, Manifest{Lineage: "fuzz", Revision: 1, Analyser: Analyser, Ranking: Ranking}} {
		raw, err := CanonicalCBOR(record)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint8(record.Kind()), raw)
	}
	f.Fuzz(func(t *testing.T, kind uint8, raw []byte) {
		if len(raw) > 16384 {
			return
		}
		k := Kind(kind)
		if !k.Valid() {
			return
		}
		var compressed bytes.Buffer
		w := gzip.NewWriter(&compressed)
		_, _ = w.Write(raw)
		_ = w.Close()
		stored := compressed.Bytes()
		sum := sha256.Sum256(stored)
		d := Descriptor{Kind: k, Digest: Digest(hex.EncodeToString(sum[:])), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}
		record, err := DecodeRecord(stored, d, Context{Private: k.Private()})
		if err != nil {
			if record != nil {
				t.Fatal("partial record on failure")
			}
			return
		}
		want, err := encMode.Marshal([]any{Magic, uint64(Major), uint64(Minor), uint64(k), oracleValue(reflect.ValueOf(record))})
		if err != nil || !bytes.Equal(want, raw) {
			t.Fatal("non-canonical record admitted", err)
		}
		encoded, ed, err := Encode(record)
		if err != nil {
			t.Fatal(err)
		}
		r, err := DecodeRecord(encoded, ed, Context{Private: k.Private()})
		if err != nil || !reflect.DeepEqual(r, record) {
			t.Fatal("roundtrip differs", err)
		}
	})
}

func TestStructuralFailuresPrecedeSubsetFailures(t *testing.T) {
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 3, 0, uint8(KindFragment)}
	for _, tc := range []struct {
		name    string
		payload []byte
		code    Code
	}{
		{"negative before truncated child", []byte{0x82, 0x20}, CodeTruncated},
		{"UTF8 before truncated child", []byte{0x82, 0x61, 0xff}, CodeTruncated},
		{"map before oversized nested array", []byte{0xb0, 0x9a, 0, 0x10, 0, 1}, CodeSize},
		{"map pair limit", []byte{0xb1}, CodeMalformed},
		{"string length overflow", []byte{0x7b, 0x80, 0, 0, 0, 0, 0, 0, 0}, CodeMalformed},
		{"array length overflow", []byte{0x9b, 0x80, 0, 0, 0, 0, 0, 0, 0}, CodeMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := append(bytes.Clone(prefix), tc.payload...)
			var out bytes.Buffer
			g := gzip.NewWriter(&out)
			_, _ = g.Write(raw)
			_ = g.Close()
			stored := out.Bytes()
			sum := sha256.Sum256(stored)
			d := Descriptor{Kind: KindFragment, Digest: Digest(hex.EncodeToString(sum[:])), StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}
			record, err := DecodeRecord(stored, d, Context{})
			if record != nil || CodeOf(err) != tc.code {
				t.Fatalf("want %s/no record, got %v/%v", tc.code, record, err)
			}
		})
	}
}

func TestTypedSchemaPreflightDoesNotAllocate(t *testing.T) {
	for _, g := range goldens(t) {
		if g.Code != "" {
			continue
		}
		t.Run(g.Name, func(t *testing.T) {
			compressed, err := gzip.NewReader(bytes.NewReader(fixture(t, g)))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(compressed)
			if err != nil {
				t.Fatal(err)
			}
			_ = compressed.Close()
			record := newRecord(g.Descriptor.Kind)
			count := testing.AllocsPerRun(10, func() {
				r := valueReader{data: raw, preflight: true}
				r.fixedArray(5)
				_ = r.text()
				_ = r.uint(64)
				_ = r.uint(64)
				_ = r.uint(8)
				readRecord(&r, record)
				if err := r.done(); err != nil {
					t.Fatal(err)
				}
			})
			if count != 0 {
				t.Fatalf("schema preflight allocated %.0f times", count)
			}
		})
	}
}

func TestTermListFrontCodingMultiByteUTF8(t *testing.T) {
	leaf := TermLeaf{
		Analyser: Analyser,
		Profile:  "en",
		Terms: TermList{
			{Key: "café", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{0}}}}}}},
			{Key: "cafê", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{1}}}}}}},
			{Key: "→", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{2}}}}}}},
			{Key: "↓", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{3}}}}}}},
			{Key: "🐟", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{4}}}}}}},
			{Key: "🐠", Field: 0, DF: 1, Surfaces: []string{}, Body: PostingBody{Postings: []Posting{{DocDelta: 0, Runs: []Run{{Weight: 24, Positions: []uint32{5}}}}}}},
		},
	}
	stored, desc, err := Encode(leaf)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRecord(stored, desc, Context{Analyser: Analyser, Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	got := decoded.(*TermLeaf)
	if len(got.Terms) != len(leaf.Terms) {
		t.Fatalf("got %d terms, want %d", len(got.Terms), len(leaf.Terms))
	}
	for i := range leaf.Terms {
		if got.Terms[i].Key != leaf.Terms[i].Key {
			t.Fatalf("term %d key %q != %q", i, got.Terms[i].Key, leaf.Terms[i].Key)
		}
	}
}
