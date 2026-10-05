package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

// TSURI-005.22 / A-SC025-008: hand-reviewed envelope from hot-term-layout.md.
// Gzip is transport only; neither CBOR encoder supplies these oracle bytes.
func postingsRootOracleRaw() []byte {
	raw := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 9,
		0x85, 0x61, 'a', 0x62, 'e', 'n', 0x63, 'r', 'u', 'n', 2,
		0x84, 2, 0x78, 0x40}
	raw = append(raw, []byte("0000000000000000000000000000000000000000000000000000000000000000")...)
	return append(raw, 0x18, 100, 0x18, 200)
}

func postingsRootFixture() *PostingsRoot {
	return &PostingsRoot{Analyser: "a", Profile: "en", Key: "run", DF: 2,
		Blocks: PostingsDirectory{Kind: KindDirectory, Digest: strings.Repeat("0", 64), StoredSize: 100, DecodedSize: 200}}
}

func postingsRootStoreRaw(tb testing.TB, raw []byte) (Descriptor, []byte) {
	tb.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		tb.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	stored := buf.Bytes()
	sum := sha256.Sum256(stored)
	return Descriptor{Kind: KindPostingsRoot, Digest: hex.EncodeToString(sum[:]),
		StoredSize: uint32(len(stored)), DecodedSize: uint32(len(raw))}, stored
}

func postingsRootUnzip(tb testing.TB, stored []byte) []byte {
	tb.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(stored))
	if err != nil {
		tb.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		tb.Fatal(err)
	}
	if err := zr.Close(); err != nil {
		tb.Fatal(err)
	}
	return raw
}

// Offsets refer to the 93-byte oracle, never to an encoder's output.
func postingsRootReplace(raw []byte, start, end int, replacement ...byte) []byte {
	out := append([]byte(nil), raw[:start]...)
	out = append(out, replacement...)
	return append(out, raw[end:]...)
}

func postingsRootWantCode(t *testing.T, err error, want Code) {
	t.Helper()
	var typed *Error
	if err == nil || !errors.As(err, &typed) || typed.Code != want || CodeOf(err) != want {
		t.Fatalf("error = %v; want typed %s", err, want)
	}
}

func postingsRootRejectRaw(t *testing.T, raw []byte, want Code) {
	t.Helper()
	d, stored := postingsRootStoreRaw(t, raw)
	r, err := DecodeRecord(d, stored)
	postingsRootWantCode(t, err, want)
	if r != nil {
		t.Fatalf("failure returned record %T: %+v", r, r)
	}
	postingsRootWantCode(t, Decode(d, stored, &PostingsRoot{}), want)
	known, err := decodeTyped(raw, d, &PostingsRoot{})
	if !known {
		t.Fatal("PostingsRoot is not registered with the builtin typed decoder")
	}
	postingsRootWantCode(t, err, want)
}

func TestPostingsRootIndependentRoundTrip(t *testing.T) {
	raw := postingsRootOracleRaw()
	if len(raw) != 93 || KindPostingsRoot != Kind(9) {
		t.Fatal("oracle length or wire-kind allocation changed")
	}
	if r := NewRecord(KindPostingsRoot); reflect.TypeOf(r) != reflect.TypeOf(&PostingsRoot{}) || r.Kind() != KindPostingsRoot {
		t.Fatalf("NewRecord(9) = %T", r)
	}
	want := postingsRootFixture()
	if got := want.Blocks.Descriptor(); got != (Descriptor{Kind: KindDirectory, Digest: strings.Repeat("0", 64), StoredSize: 100, DecodedSize: 200}) {
		t.Fatalf("nested descriptor = %+v", got)
	}
	d, stored := postingsRootStoreRaw(t, raw)
	r, err := DecodeRecord(d, stored)
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("independent decode = %+v, %v; want %+v", r, err, want)
	}
	var direct PostingsRoot
	if err := Decode(d, stored, &direct); err != nil || !reflect.DeepEqual(&direct, want) {
		t.Fatalf("direct decode = %+v, %v", direct, err)
	}
	var builtin PostingsRoot
	if known, err := decodeTyped(raw, d, &builtin); !known || err != nil || !reflect.DeepEqual(&builtin, want) {
		t.Fatalf("builtin decode = %+v, known %v, error %v", builtin, known, err)
	}
	var previous []byte
	var previousDescriptor Descriptor
	for _, rec := range []Record{want, r} {
		encoded, desc, err := Encode(rec)
		if err != nil {
			t.Fatal(err)
		}
		if got := postingsRootUnzip(t, encoded); !bytes.Equal(got, raw) {
			t.Fatalf("encoded envelope = %x; want %x", got, raw)
		}
		sum := sha256.Sum256(encoded)
		if desc.Kind != KindPostingsRoot || desc.DecodedSize != 93 || desc.StoredSize != uint32(len(encoded)) || desc.Digest != hex.EncodeToString(sum[:]) {
			t.Fatalf("encoded descriptor = %+v", desc)
		}
		if previous != nil && (!bytes.Equal(previous, encoded) || previousDescriptor != desc) {
			t.Fatal("repeated encoding changed stored bytes or descriptor")
		}
		previous, previousDescriptor = encoded, desc
		if again, err := DecodeRecord(desc, encoded); err != nil || !reflect.DeepEqual(again, want) {
			t.Fatalf("round trip = %+v, %v", again, err)
		}
	}
}

func TestPostingsRootUnicodeIdentity(t *testing.T) {
	// Independent literal payload: UTF-8 text heads count bytes, not runes.
	raw := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 1, 0, 9,
		0x85, 0x62, 0xc3, 0xa1, 0x62, 0xc3, 0xa9, 0x64, 0xf0, 0x9f, 0x98, 0x80, 1,
		0x84, 2, 0x78, 0x40}
	raw = append(raw, []byte(strings.Repeat("0", 64))...)
	raw = append(raw, 0x18, 100, 0x18, 200)
	d, stored := postingsRootStoreRaw(t, raw)
	want := postingsRootFixture()
	want.Analyser, want.Profile, want.Key, want.DF = "á", "é", "😀", 1
	r, err := DecodeRecord(d, stored)
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("Unicode decode = %+v, %v", r, err)
	}
	encoded, _, err := Encode(want)
	if err != nil || !bytes.Equal(postingsRootUnzip(t, encoded), raw) {
		t.Fatalf("Unicode encode differs from oracle: %v", err)
	}
}

func TestPostingsRootDFBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		df   uint32
		head []byte
	}{
		{"one", 1, []byte{1}},
		{"MaxUint32", 0xffffffff, []byte{0x1a, 255, 255, 255, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := postingsRootReplace(postingsRootOracleRaw(), 20, 21, tc.head...)
			d, stored := postingsRootStoreRaw(t, raw)
			want := postingsRootFixture()
			want.DF = tc.df
			r, err := DecodeRecord(d, stored)
			if err != nil || !reflect.DeepEqual(r, want) {
				t.Fatalf("decode = %+v, %v", r, err)
			}
			encoded, _, err := Encode(want)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(postingsRootUnzip(t, encoded), raw) {
				t.Fatal("DF boundary encoding differs from literal oracle")
			}
		})
	}
	postingsRootRejectRaw(t, postingsRootReplace(postingsRootOracleRaw(), 20, 21, 0x1b, 0, 0, 0, 1, 0, 0, 0, 0), CodeOverflow)
}

// The recorded compile-ready baseline omitted this semantic check.
// This regression is independent of registration or encoder-derived fixtures.
func TestPostingsRootRejectsZeroDF(t *testing.T) {
	t.Run("Validate", func(t *testing.T) {
		r := postingsRootFixture()
		r.DF = 0
		postingsRootWantCode(t, r.Validate(), CodeInvalid)
	})
	t.Run("Encode", func(t *testing.T) {
		r := postingsRootFixture()
		r.DF = 0
		stored, d, err := Encode(r)
		postingsRootWantCode(t, err, CodeInvalid)
		if stored != nil || d != (Descriptor{}) {
			t.Fatal("invalid encode returned output")
		}
	})
	t.Run("Decode", func(t *testing.T) {
		postingsRootRejectRaw(t, postingsRootReplace(postingsRootOracleRaw(), 20, 21, 0), CodeInvalid)
	})
}

func TestPostingsRootInvalidFields(t *testing.T) {
	for _, tc := range []struct {
		name       string
		start, end int
		bytes      []byte
		code       Code
	}{
		{"empty analyser", 11, 13, []byte{0x60}, CodeInvalid},
		{"empty profile", 13, 16, []byte{0x60}, CodeInvalid},
		{"empty key", 16, 20, []byte{0x60}, CodeInvalid},
		{"leaf blocks", 22, 23, []byte{1}, CodeDescriptor},
		{"root blocks", 22, 23, []byte{9}, CodeDescriptor},
		{"unknown blocks kind", 22, 23, []byte{0}, CodeDescriptor},
		{"short digest", 23, 89, []byte{0x61, '0'}, CodeDescriptor},
		{"uppercase digest", 25, 26, []byte{'A'}, CodeDescriptor},
		{"nonhex digest", 25, 26, []byte{'g'}, CodeDescriptor},
		{"zero stored size", 89, 91, []byte{0}, CodeSize},
		{"zero decoded size", 91, 93, []byte{0}, CodeSize},
		{"stored limit", 89, 91, []byte{0x1a, 0, 0x80, 0, 1}, CodeSize},
		{"decoded limit", 91, 93, []byte{0x1a, 1, 0, 0, 1}, CodeSize},
		{"stored overflow", 89, 91, []byte{0x1b, 0, 0, 0, 1, 0, 0, 0, 0}, CodeOverflow},
		{"decoded overflow", 91, 93, []byte{0x1b, 0, 0, 0, 1, 0, 0, 0, 0}, CodeOverflow},
		{"kind overflow", 22, 23, []byte{0x19, 1, 0}, CodeOverflow},
		{"analyser type", 11, 13, []byte{0}, CodeMalformed},
		{"profile type", 13, 16, []byte{0}, CodeMalformed},
		{"key type", 16, 20, []byte{0}, CodeMalformed},
		{"df type", 20, 21, []byte{0x60}, CodeMalformed},
		{"blocks type", 21, 93, []byte{0x60}, CodeMalformed},
		{"kind type", 22, 23, []byte{0x60}, CodeMalformed},
		{"digest type", 23, 89, []byte{0}, CodeMalformed},
		{"stored type", 89, 91, []byte{0x60}, CodeMalformed},
		{"decoded type", 91, 93, []byte{0x60}, CodeMalformed},
		{"invalid UTF8", 12, 13, []byte{255}, CodeMalformed},
		{"short payload", 10, 93, []byte{0x84, 0x61, 'a', 0x62, 'e', 'n', 0x63, 'r', 'u', 'n', 2}, CodeMalformed},
		{"short blocks", 21, 93, []byte{0x83, 2, 0x60, 1}, CodeMalformed},
		{"wide DF", 20, 21, []byte{0x18, 2}, CodeNonCanonical},
		{"wide payload array", 10, 11, []byte{0x98, 5}, CodeNonCanonical},
		{"wide blocks array", 21, 22, []byte{0x98, 4}, CodeNonCanonical},
		{"wide analyser text", 11, 12, []byte{0x78, 1}, CodeNonCanonical},
		{"wide digest text", 23, 25, []byte{0x79, 0, 64}, CodeNonCanonical},
		{"wide stored size", 89, 91, []byte{0x19, 0, 100}, CodeNonCanonical},
		{"wide envelope kind", 9, 10, []byte{0x18, 9}, CodeNonCanonical},
	} {
		t.Run(tc.name, func(t *testing.T) {
			postingsRootRejectRaw(t, postingsRootReplace(postingsRootOracleRaw(), tc.start, tc.end, tc.bytes...), tc.code)
		})
	}
	for _, at := range []int{0, 10, 21} {
		raw := postingsRootOracleRaw()
		raw[at]++ // One extra, structurally present array element.
		raw = append(raw, 0)
		postingsRootRejectRaw(t, raw, CodeMalformed)
	}
	// A JSON-style map is forbidden even if it has the descriptor fields.
	raw := postingsRootReplace(postingsRootOracleRaw(), 21, 93, 0xa0)
	d, stored := postingsRootStoreRaw(t, raw)
	r, err := DecodeRecord(d, stored)
	postingsRootWantCode(t, err, CodeMalformed)
	if r != nil {
		t.Fatal("map descriptor failure returned a record")
	}
}

func TestPostingsRootFailurePrecedence(t *testing.T) {
	base := postingsRootOracleRaw()
	// Earlier noncanonical DF loses to a later field error.
	for _, tc := range []struct {
		head []byte
		code Code
	}{
		{[]byte{0x60}, CodeMalformed},
		{[]byte{0x1b, 0, 0, 0, 1, 0, 0, 0, 0}, CodeOverflow},
	} {
		raw := postingsRootReplace(base, 91, 93, tc.head...)
		raw = postingsRootReplace(raw, 20, 21, 0x18, 2)
		postingsRootRejectRaw(t, raw, tc.code)
	}
	// An empty identity is semantic; a later field error wins.
	raw := postingsRootReplace(base, 91, 93, 0x60)
	raw = postingsRootReplace(raw, 11, 13, 0x60)
	postingsRootRejectRaw(t, raw, CodeMalformed)
	// Noncanonical encoding wins over zero DF and an invalid nested kind.
	postingsRootRejectRaw(t, postingsRootReplace(base, 20, 21, 0x18, 0), CodeNonCanonical)
	raw = postingsRootReplace(base, 22, 23, 1)
	raw = postingsRootReplace(raw, 20, 21, 0x18, 2)
	postingsRootRejectRaw(t, raw, CodeNonCanonical)

	d, stored := postingsRootStoreRaw(t, postingsRootReplace(base, 20, 21, 0x60))
	for _, tc := range []struct {
		name   string
		mutate func(*Descriptor)
		code   Code
	}{
		{"descriptor before size and payload", func(d *Descriptor) { d.Digest = "bad"; d.StoredSize = MaxStoredSize + 1 }, CodeDescriptor},
		{"size before digest and payload", func(d *Descriptor) { d.StoredSize++; d.Digest = strings.Repeat("f", 64) }, CodeSize},
		{"digest before payload", func(d *Descriptor) { d.Digest = strings.Repeat("f", 64) }, CodeDigest},
		{"unknown kind", func(d *Descriptor) { d.Kind = 255 }, CodeDescriptor},
		{"envelope kind", func(d *Descriptor) { d.Kind = KindDirectory }, CodeKind},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := d
			tc.mutate(&bad)
			r, err := DecodeRecord(bad, stored)
			postingsRootWantCode(t, err, tc.code)
			if r != nil {
				t.Fatal("failure returned a record")
			}
		})
	}
	postingsRootWantCode(t, Decode(d, stored, &Directory{}), CodeDescriptor)
	postingsRootRejectRaw(t, postingsRootReplace(base, 7, 8, 2), CodeUnsupportedMajor)
	// Structural validation rejects trailing data before the typed reader runs.
	d, stored = postingsRootStoreRaw(t, append(postingsRootOracleRaw(), 0))
	r, err := DecodeRecord(d, stored)
	postingsRootWantCode(t, err, CodeMalformed)
	if r != nil {
		t.Fatal("trailing data failure returned a record")
	}
}

func TestPostingsRootRequireAnalyser(t *testing.T) {
	r := postingsRootFixture()
	for _, tc := range []struct{ version, profile string }{
		{"a", "en"}, {"other", "en"}, {"a", "pt"}, {"", "en"}, {"a", ""},
	} {
		err := r.RequireAnalyser(tc.version, tc.profile)
		if tc.version == "a" && tc.profile == "en" {
			if err != nil {
				t.Fatal(err)
			}
		} else {
			postingsRootWantCode(t, err, CodeAnalyser)
		}
	}
	if !reflect.DeepEqual(r, postingsRootFixture()) {
		t.Fatal("RequireAnalyser mutated the root")
	}
}

func BenchmarkPostingsRootCodec(b *testing.B) {
	b.Run("Encode", func(b *testing.B) {
		b.StopTimer()
		r := postingsRootFixture()
		b.ReportAllocs()
		b.ResetTimer()
		b.StartTimer()
		for i := 0; i < b.N; i++ {
			if _, _, err := Encode(r); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Decode", func(b *testing.B) {
		b.StopTimer()
		d, stored := postingsRootStoreRaw(b, postingsRootOracleRaw())
		b.ReportAllocs()
		b.ResetTimer()
		b.StartTimer()
		for i := 0; i < b.N; i++ {
			if _, err := DecodeRecord(d, stored); err != nil {
				b.Fatal(err)
			}
		}
	})
}
