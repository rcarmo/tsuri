package index

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestPackedTermFlagsAndOwnership(t *testing.T) {
	if unsafe.Sizeof(packedTerm{}) > 40 {
		t.Fatal("packed occurrence grew beyond 40 bytes")
	}
	for _, origin := range []string{"body", "heading", "attribute"} {
		for _, kind := range []string{analysis.KindWord, analysis.KindCompound, analysis.KindEmoji} {
			for _, variant := range []bool{false, true} {
				term := analysis.Term{Key: "key", Surface: "café", Position: 7, Weight: 168, Origin: origin, Kind: kind, Variant: variant}
				a := analysis.Analysis{WordCount: 8, Terms: []analysis.Term{term}}
				got, err := packFieldDocument(99, a)
				if err != nil || got.id != 99 || got.words != 8 || !reflect.DeepEqual(got.terms[0].analysisTerm(), term) {
					t.Fatalf("round-trip %+v %v", got, err)
				}
				a.Terms[0].Key = "changed"
				if got.terms[0].key != "key" {
					t.Fatal("packed terms borrow caller mutable storage")
				}
			}
		}
	}
}

func TestTermDictionaryBoundedAndImmutable(t *testing.T) {
	words := make(termInterner)
	a := words.intern(strings.Clone("a shared word"))
	b := words.intern(strings.Clone("a shared word"))
	if unsafe.StringData(a) != unsafe.StringData(b) {
		t.Fatal("frequent strings were copied")
	}
	for i := 0; i < 10000; i++ {
		value := fmt.Sprint(i)
		if words.intern(value) != value || len(words) > internedTermsLimit {
			t.Fatal("dictionary value or bound changed")
		}
	}
	if a != "a shared word" {
		t.Fatal("eviction changed a retained string")
	}
}
