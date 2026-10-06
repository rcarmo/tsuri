package format

import (
	"bytes"
	"reflect"
	"testing"
)

func TestQueryStatsHandwritten(t *testing.T) {
	// kind10, [en,[0,7,4294967288],[0,1,23]]; independent of Encode.
	raw := columnBytes(t, Kind(10), "8362656e8300071afffffff883000117")
	d, stored := store(t, Kind(10), raw)
	r, err := DecodeRecord(d, stored)
	if err != nil {
		t.Fatal(err)
	}
	v := reflect.ValueOf(r).Elem()
	if v.Type().Name() != "QueryStats" || !reflect.DeepEqual(v.FieldByName("Docs").Interface(), []uint32{0, 7, 4294967288}) || !reflect.DeepEqual(v.FieldByName("WordCounts").Interface(), []uint32{0, 1, 23}) {
		t.Fatalf("query-only record %#v", r)
	}
	again, desc, err := Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := gunzip(again, desc.DecodedSize)
	if err != nil || !bytes.Equal(plain, raw) {
		t.Fatalf("golden roundtrip %x %v", plain, err)
	}
	legacy, err := legacyDecodeRaw(raw, Kind(10))
	if err != nil || !reflect.DeepEqual(legacy, r) {
		t.Fatalf("independent decoder %v %v", legacy, err)
	}
}
func TestQueryStatsMalformed(t *testing.T) {
	for _, tc := range []struct {
		payload string
		code    Code
	}{
		{"8362656e8080", CodeInvalid},
		{"836081008100", CodeInvalid},
		{"8362656e810080", CodeInvalid},
		{"8362656e820000820001", CodeOrder},
		{"8362656e821affffffff01820001", CodeOverflow},
		{"8362656e8118008100", CodeNonCanonical},
		{"8362656e8100811b0000000100000000", CodeOverflow},
		{"8362656e8100f6", CodeMalformed},
	} {
		d, b := store(t, Kind(10), columnBytes(t, Kind(10), tc.payload))
		r, err := DecodeRecord(d, b)
		if r != nil || CodeOf(err) != tc.code {
			t.Fatalf("%s record%v error%v want%s", tc.payload, r, err, tc.code)
		}
	}
}
