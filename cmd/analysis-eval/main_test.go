package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestEvaluateCounts(t *testing.T) {
	words := []string{"ab", "abc", "xy", "xyz", "qq"}
	stem := func(w string) string { return w[:2] }
	fold := func(w string) string { return w }
	identity := func(w string) []string { return []string{w} }
	joined := func(w string) []string {
		if w == "abc" || w == "xy" {
			return []string{"K"}
		}
		return []string{w}
	}
	res := evaluate(words, stem, fold, joined, identity)
	if res.Exact != (ratio{5, 5}) || res.SameAccent != (ratio{0, 4}) {
		t.Fatalf("exact %v, same accent %v", res.Exact, res.SameAccent)
	}
	if res.Classes != 3 || res.Components != 2 || res.ClassesInMulti != 2 {
		t.Fatalf("classes %d, components %d, in multi %d", res.Classes, res.Components, res.ClassesInMulti)
	}
	want := []connection{{Key: "K", ClassA: "ab", WordA: "abc", ClassB: "xy", WordB: "xy"}}
	if res.NewlyConnected != 1 || !reflect.DeepEqual(res.NewlyConnectedList, want) {
		t.Fatalf("new connections %+v", res.NewlyConnectedList)
	}
	// The baseline compared with itself connects nothing new.
	if res := evaluate(words, stem, fold, identity, identity); res.NewlyConnected != 0 || res.Components != 3 {
		t.Fatalf("baseline: %+v", res)
	}
}

func TestEvaluateAccentsAndPlurals(t *testing.T) {
	words := []string{"mão", "mãos"}
	stem := func(w string) string { return "m" }
	fold := func(w string) string { return strings.ReplaceAll(w, "ã", "a") }
	plain := func(w string) []string { return []string{w} }
	res := evaluate(words, stem, fold, plain, plain)
	if res.Exact != (ratio{0, 2}) || res.Plurals != (ratio{0, 1}) {
		t.Fatalf("exact %v, plurals %v", res.Exact, res.Plurals)
	}
	folded := func(w string) []string { return []string{"m"} }
	if res := evaluate(words, stem, fold, folded, plain); res.Exact != (ratio{2, 2}) || res.Plurals != (ratio{1, 1}) || res.NeitherAccented != (ratio{2, 2}) {
		t.Fatalf("folded: %+v", res)
	}
}
