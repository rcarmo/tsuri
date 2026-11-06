package format

import (
	"strings"
	"testing"
)

func TestDecodedRecordsOwnStorageAcrossScratchReuse(t *testing.T) {
	a := Fragment{DocID: 7, URL: "/a", Text: strings.Repeat("first café ", 2000)}
	b := Fragment{DocID: 9, URL: "/b", Text: strings.Repeat("other text ", 2000)}
	ar, ad, err := Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	br, bd, err := Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	first, err := DecodeRecord(ar, ad, Context{})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		second, err := DecodeRecord(br, bd, Context{})
		if err != nil || second.(*Fragment).Text != b.Text {
			t.Fatal(err)
		}
	}
	if first.(*Fragment).Text != a.Text || first.(*Fragment).URL != "/a" {
		t.Fatal("decoded strings borrow pooled bytes")
	}
	ar[0] ^= 1
	if first.(*Fragment).Text != a.Text {
		t.Fatal("decoded output borrows supplied bytes")
	}
}

func TestCodecScratchIsBounded(t *testing.T) {
	record := Fragment{URL: "/large", Text: strings.Repeat("x", maxCodecScratch+10000)}
	stored, d, err := Encode(record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRecord(stored, d, Context{}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-idleReader:
		if cap(r.scratch) > maxCodecScratch {
			t.Fatal("oversized raw scratch retained")
		}
		idleReader <- r
	default:
		t.Fatal("successful decoder not cached")
	}
	select {
	case w := <-idleWriter:
		if w.buffer.Cap() > maxCodecScratch {
			t.Fatal("oversized encoded scratch retained")
		}
		idleWriter <- w
	default:
		t.Fatal("successful encoder not cached")
	}
}
