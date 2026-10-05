package format

import (
	"bytes"
	"encoding/hex"
	"math"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// These CBOR arrays are hand-written, independently of Encode.
func columnBytes(t *testing.T, kind Kind, payload string) []byte {
	t.Helper()
	b, err := hex.DecodeString("856574737572690100" + hex.EncodeToString([]byte{byte(kind)}) + payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestColumnsHandwritten(t *testing.T) {
	digest := "7840" + strings.Repeat("61", 64)
	for _, tc := range []struct {
		kind          Kind
		payload, name string
	}{
		{6, "8462656e8300071afffffff883622f61622f62622f6383000117", "QueryValues"},
		{7, "8562656e8300071afffffff883" + digest + digest + digest + "8301020383040506", "FragmentRefs"},
		{8, "8562656e6173008300071afffffff8836130622d316431303030", "SortValues"},
		{8, "8562656e6173018300071afffffff883616161626163", "SortValues"},
	} {
		t.Run(tc.name+tc.payload[:2], func(t *testing.T) {
			raw := columnBytes(t, tc.kind, tc.payload)
			d, stored := store(t, tc.kind, raw)
			r, err := DecodeRecord(d, stored)
			if err != nil {
				t.Fatal(err)
			}
			if reflect.TypeOf(r).Elem().Name() != tc.name {
				t.Fatalf("type %T", r)
			}
			docs := reflect.ValueOf(r).Elem().FieldByName("Docs").Interface()
			if !reflect.DeepEqual(docs, []uint32{0, 7, 4294967288}) {
				t.Fatalf("deltas: %v", docs)
			}
			if reflect.ValueOf(r).Elem().FieldByName("Profile").String() != "en" {
				t.Fatal("profile")
			}
			var want Record
			switch tc.kind {
			case KindQueryValues:
				want = &QueryValues{Profile: "en", Docs: []uint32{0, 7, 4294967288}, URLs: []string{"/a", "/b", "/c"}, WordCounts: []uint32{0, 1, 23}}
			case KindFragmentRefs:
				want = &FragmentRefs{Profile: "en", Docs: []uint32{0, 7, 4294967288}, Digests: []string{strings.Repeat("a", 64), strings.Repeat("a", 64), strings.Repeat("a", 64)}, StoredSizes: []uint32{1, 2, 3}, DecodedSizes: []uint32{4, 5, 6}}
			case KindSortValues:
				values := []string{"0", "-1", "1000"}
				typ := SortTypeNumber
				if strings.Contains(tc.payload, "617301") {
					typ = SortTypeString
					values = []string{"a", "b", "c"}
				}
				want = &SortValues{Profile: "en", Field: "s", Type: typ, Docs: []uint32{0, 7, 4294967288}, Values: values}
			}
			if !reflect.DeepEqual(r, want) {
				t.Fatalf("got %#v, want %#v", r, want)
			}
			legacy, err := legacyDecodeRaw(raw, tc.kind)
			if err != nil || !reflect.DeepEqual(legacy, r) {
				t.Fatalf("legacy: %v, %v", legacy, err)
			}
			if known, err := decodeTyped(raw, d, NewRecord(tc.kind)); !known || err != nil {
				t.Fatalf("typed: %v %v", known, err)
			}
			again, desc, err := Encode(r)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := gunzip(again, desc.DecodedSize)
			if err != nil || !bytes.Equal(plain, raw) {
				t.Fatalf("round-trip bytes: %x, %v", plain, err)
			}
			decoded, err := DecodeRecord(desc, again)
			if err != nil || !reflect.DeepEqual(decoded, r) {
				t.Fatalf("round-trip: %v, %v", decoded, err)
			}
		})
	}
}

func TestColumnsMalformed(t *testing.T) {
	digest := "7840" + strings.Repeat("61", 64)
	for _, tc := range []struct {
		name    string
		kind    Kind
		payload string
		code    Code
	}{
		{"query empty", 6, "8462656e808080", CodeInvalid},
		{"profile empty", 6, "846081008161758100", CodeInvalid},
		{"length mismatch", 6, "8462656e8100808100", CodeInvalid},
		{"duplicate ID", 6, "8462656e8200008261756176820001", CodeOrder},
		{"delta overflow", 6, "8462656e821affffffff018261756176820001", CodeOverflow},
		{"ID width", 6, "8462656e811b00000001000000008161758100", CodeOverflow},
		{"unsafe URL", 6, "8462656e810081632f2f788100", CodeInvalid},
		{"word count width", 6, "8462656e8100816175811b0000000100000000", CodeOverflow},
		{"wide integer", 6, "8462656e8118008161758100", CodeNonCanonical},
		{"wide record", 6, "980462656e81008161758100", CodeNonCanonical},
		{"null column", 6, "8462656e8100f68100", CodeMalformed},
		{"wrong layout", 6, "8362656e8100816175", CodeMalformed},
		{"UTF8", 6, "8461ff81008161758100", CodeMalformed},
		{"fragment empty", 7, "8562656e80808080", CodeInvalid},
		{"fragment lengths", 7, "8562656e810081" + digest + "808101", CodeInvalid},
		{"bad digest", 7, "8562656e810081616181018101", CodeInvalid},
		{"zero stored size", 7, "8562656e810081" + digest + "81008101", CodeSize},
		{"stored limit", 7, "8562656e810081" + digest + "811a008000018101", CodeSize},
		{"zero decoded size", 7, "8562656e810081" + digest + "81018100", CodeSize},
		{"decoded limit", 7, "8562656e810081" + digest + "8101811a01000001", CodeSize},
		{"sort empty", 8, "8562656e6173008080", CodeInvalid},
		{"sort lengths", 8, "8562656e617300810080", CodeInvalid},
		{"sort field", 8, "8562656e60008100816130", CodeInvalid},
		{"sort NUL field", 8, "8562656e6100008100816130", CodeInvalid},
		{"sort type", 8, "8562656e6173028100816130", CodeInvalid},
		{"sort type width", 8, "8562656e61731901008100816130", CodeOverflow},
		{"noncanonical number", 8, "8562656e617300810081622d30", CodeInvalid},
		{"infinite number", 8, "8562656e617300810081642b496e66", CodeInvalid},
		{"empty string sort", 8, "8562656e61730181008160", CodeInvalid},
		{"NUL string sort", 8, "8562656e6173018100816100", CodeInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := columnBytes(t, tc.kind, tc.payload)
			d, s := store(t, tc.kind, raw)
			r, err := DecodeRecord(d, s)
			if CodeOf(err) != tc.code || r != nil {
				t.Fatalf("got %v, %v; want %s", r, err, tc.code)
			}
		})
	}
}

func TestColumnsDirectoryKinds(t *testing.T) {
	for k := Kind(1); k <= 9; k++ {
		d := &Directory{Entries: []DirEntry{{Low: "a", High: "z", Kind: k, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}}}
		err := d.Validate()
		want := k != 4 && k <= 9
		if (err == nil) != want {
			t.Errorf("kind %d: %v", k, err)
		}
	}
}

func TestColumnsAPI(t *testing.T) {
	deltas := []uint32{0, 7, math.MaxUint32 - 7}
	if got := ColumnIDs(deltas); !reflect.DeepEqual(got, []uint32{0, 7, math.MaxUint32}) {
		t.Fatalf("IDs: %v", got)
	}
	if !reflect.DeepEqual(deltas, []uint32{0, 7, math.MaxUint32 - 7}) {
		t.Fatal("ColumnIDs changed input")
	}
	if len(ColumnIDs(nil)) != 0 {
		t.Fatal("empty IDs")
	}
	for _, r := range []Record{
		&QueryValues{Profile: "en", Docs: []uint32{math.MaxUint32}, URLs: []string{"/"}, WordCounts: []uint32{math.MaxUint32}},
		&FragmentRefs{Profile: "en", Docs: []uint32{math.MaxUint32}, Digests: []string{strings.Repeat("f", 64)}, StoredSizes: []uint32{MaxStoredSize}, DecodedSizes: []uint32{MaxDecodedSize}},
		&SortValues{Profile: "pt", Field: "date", Type: SortTypeNumber, Docs: []uint32{math.MaxUint32}, Values: []string{"1e+20"}},
	} {
		s, d, err := Encode(r)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeRecord(d, s)
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("%T roundtrip: %v %v", r, got, err)
		}
		if d.Path() != "objects/"+d.Digest+".cbor.gz" {
			t.Fatal(d.Path())
		}
	}
	for _, r := range []Record{
		&QueryValues{}, &FragmentRefs{}, &SortValues{},
		&QueryValues{Profile: "en", Docs: []uint32{0}, URLs: []string{"javascript:alert(1)"}, WordCounts: []uint32{0}},
		&FragmentRefs{Profile: "en", Docs: []uint32{0}, Digests: []string{strings.Repeat("A", 64)}, StoredSizes: []uint32{1}, DecodedSizes: []uint32{1}},
		&SortValues{Profile: "en", Field: "x", Type: SortTypeNumber, Docs: []uint32{0}, Values: []string{"01"}},
	} {
		s, _, err := Encode(r)
		if err == nil || s != nil {
			t.Fatalf("encoded invalid %T: %v", r, err)
		}
	}
}

func TestColumnsTypedPrecedence(t *testing.T) {
	rng := rand.New(rand.NewSource(6))
	for _, r := range []Record{
		&QueryValues{Profile: "en", Docs: []uint32{0, math.MaxUint32}, URLs: []string{"a", "b"}, WordCounts: []uint32{0, 1}},
		&FragmentRefs{Profile: "en", Docs: []uint32{0}, Digests: []string{strings.Repeat("a", 64)}, StoredSizes: []uint32{1}, DecodedSizes: []uint32{1}},
		&SortValues{Profile: "en", Field: "f", Type: SortTypeString, Docs: []uint32{0}, Values: []string{"v"}},
	} {
		payload, err := encMode.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encMode.Marshal(envelope{Magic: Magic, Major: Major, Kind: r.Kind(), Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 1000; i++ {
			b := bytes.Clone(raw)
			if i > 0 {
				b[rng.Intn(len(b))] = byte(rng.Intn(256))
			}
			want, we := legacyDecodeRaw(b, r.Kind())
			got := NewRecord(r.Kind())
			ge := checkTypes(b)
			if ge == nil {
				known, err := decodeTyped(b, Descriptor{Kind: r.Kind()}, got)
				if !known {
					t.Fatalf("untyped %T", r)
				}
				ge = err
			}
			if CodeOf(ge) != CodeOf(we) || (ge == nil && !reflect.DeepEqual(got, want)) {
				t.Fatalf("%T bytes %x: typed %v, legacy %v", r, b, ge, we)
			}
		}
	}
}
