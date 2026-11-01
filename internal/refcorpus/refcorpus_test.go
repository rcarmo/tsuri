package refcorpus

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRNGIsDeterministicAndSeparatesStreams(t *testing.T) {
	a, b, c := newRNG(1, purposePara, 7), newRNG(1, purposePara, 7), newRNG(1, purposePara, 8)
	same := true
	for range 64 {
		x, y, z := a.next(), b.next(), c.next()
		if x != y {
			t.Fatalf("same parts gave different streams")
		}
		if x != z {
			same = false
		}
	}
	if same {
		t.Fatalf("different parts gave the same stream")
	}
	r := newRNG(42)
	for range 10000 {
		if v := r.between(3, 5); v < 3 || v > 5 {
			t.Fatalf("between(3, 5) = %d", v)
		}
	}
}

// TestSplitMix64Reference pins the generator to the published SplitMix64
// output for state 0, so a refactor cannot silently change every corpus.
func TestSplitMix64Reference(t *testing.T) {
	r := &rng{s: 0}
	want := []uint64{0xe220a8397b1dcdaf, 0x6e789e6aa1b965f4, 0x06c45d188009454f}
	for i, w := range want {
		if got := r.next(); got != w {
			t.Fatalf("output %d = %#x, want %#x", i, got, w)
		}
	}
}

func TestZipfTableFavoursLowRanks(t *testing.T) {
	cum := zipfTable(1000)
	r := newRNG(9)
	counts := make([]int, 1000)
	for range 200000 {
		counts[r.weighted(cum)]++
	}
	// Zipf(1) over 1,000 ranks gives rank 0 about 13.4 % and rank 1 about 6.7 %.
	if counts[0] < 25000 || counts[0] > 28500 {
		t.Fatalf("rank 0 drawn %d times of 200000", counts[0])
	}
	if counts[1] < 12000 || counts[1] > 14800 {
		t.Fatalf("rank 1 drawn %d times of 200000", counts[1])
	}
}

func TestVocabularyIsUniqueDeterministicAndLanguageShaped(t *testing.T) {
	for _, l := range []Language{{"en", 5000}, {"pt", 5000}} {
		v := vocab(l)
		if len(v.words) != l.Words {
			t.Fatalf("%s: %d words, want %d", l.Code, len(v.words), l.Words)
		}
		if v.words[0] != functionWords[l.Code][0] {
			t.Fatalf("%s: rank 0 is %q", l.Code, v.words[0])
		}
		seen := map[string]bool{}
		accented := 0
		for _, w := range v.words {
			if w == "" || seen[w] || !utf8.ValidString(w) || strings.ContainsAny(w, " <>&\"'") {
				t.Fatalf("%s: bad or duplicate word %q", l.Code, w)
			}
			seen[w] = true
			if strings.ContainsAny(w, "áéíóúâêôãõç") {
				accented++
			}
		}
		if l.Code == "en" && accented != 0 {
			t.Fatalf("en: %d accented words", accented)
		}
		if l.Code == "pt" && accented < l.Words/5 {
			t.Fatalf("pt: only %d accented words", accented)
		}
		// A fresh build gives the same words.
		vocabMu.Lock()
		delete(vocabCache, l)
		vocabMu.Unlock()
		again := vocab(l)
		for i := range v.words {
			if again.words[i] != v.words[i] {
				t.Fatalf("%s: rank %d changed from %q to %q", l.Code, i, v.words[i], again.words[i])
			}
		}
	}
}
