package search

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// Each leaf is hand-authored; units must fetch and decode the native route.
func characterizationMatcher(t *testing.T, terms ...format.TermPostings) *matcher {
	t.Helper()
	files := map[string][]byte{}
	var entries []format.DirEntry
	for _, term := range terms {
		leaf := stagedRecord(t, files, &format.PostingsLeaf{
			Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{term},
		})
		entries = append(entries, stagedEntry(leaf, term.Key, term.Key))
	}
	child := stagedDir(t, files, entries...)
	root := stagedDir(t, files, stagedEntry(child, terms[0].Key, terms[len(terms)-1].Key))
	return prefixMatcher(files, format.LanguageRoot{Profile: "en", Documents: 2, TotalWords: 64, Postings: root})
}

func characterizationWord(key string) analysis.QueryWord {
	return analysis.QueryWord{Terms: []analysis.Term{{Key: key}}}
}

func characterizationUnits(t *testing.T, m *matcher, c clause, want []map[uint32]map[uint32]hit) {
	t.Helper()
	got, err := m.units(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	actual := make([]map[uint32]map[uint32]hit, len(got))
	for i, unit := range got {
		actual[i] = map[uint32]map[uint32]hit{}
		for id, occurrences := range unit {
			actual[i][id] = map[uint32]hit{}
			for _, x := range occurrences {
				actual[i][id][x.position] = x.counted()
			}
		}
	}
	if !reflect.DeepEqual(actual, want) {
		t.Fatalf("units: %#v; want %#v", got, want)
	}
	if len(m.e.fetcher.(*MapFetcher).Requests) == 0 {
		t.Fatal("units bypassed native postings route")
	}
}

func TestMatcherCharacterizationExact(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact-first", true: "variant-first"}[reverse], func(t *testing.T) {
			m := characterizationMatcher(t,
				format.TermPostings{Key: "base", Surfaces: []string{"base"}, Docs: []format.DocPosting{
					{DocDelta: 7, WordCount: 32, Runs: []format.Run{
						{Weight: 12, Positions: []uint32{0}},
						{Weight: 24, Positions: []uint32{0, 2}},
						{Weight: 96, Flags: format.VariantFlag, Positions: []uint32{0, 3}},
					}},
				}},
				format.TermPostings{Key: "folded", Surfaces: []string{"folded"}, Docs: []format.DocPosting{
					{DocDelta: 7, WordCount: 32, Runs: []format.Run{{Weight: 120, Positions: []uint32{0, 2, 2}}}},
					{DocDelta: 0xfffffff8, WordCount: 32, Runs: []format.Run{{Weight: 16, Positions: []uint32{1}}}},
				}},
			)
			defer m.e.end(nil)
			terms := []analysis.Term{{Key: "base"}, {Key: "folded", Variant: true}}
			if reverse {
				terms[0], terms[1] = terms[1], terms[0]
			}
			terms = append(terms, analysis.Term{Key: "base"}, analysis.Term{Key: "absent", Kind: analysis.KindCompound})
			characterizationUnits(t, m, clause{words: []analysis.QueryWord{{Terms: terms}}}, []map[uint32]map[uint32]hit{
				{7: {0: {value: 24}, 2: {value: 24}, 3: {variant: true, value: 48}, 4: {variant: true, value: 60}},
					0xffffffff: {1: {variant: true, value: 8}}},
			})
			if _, ok := m.terms["absent"]; ok {
				t.Fatal("compound query term was loaded")
			}
		})
	}
}

func TestMatcherCharacterizationPrefix(t *testing.T) {
	m := characterizationMatcher(t,
		format.TermPostings{Key: "pr", Surfaces: []string{"pre猫", "other"}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 32, Runs: []format.Run{
				{Weight: 16, Positions: []uint32{3}},
				{Weight: 24, Surface: 1, Positions: []uint32{5}},
			}},
		}},
		format.TermPostings{Key: "pre", Surfaces: []string{"pre"}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 32, Runs: []format.Run{{Weight: 12, Positions: []uint32{0}}}},
			{DocDelta: 0xfffffff8, WordCount: 32, Runs: []format.Run{{Weight: 24, Positions: []uint32{1}}}},
		}},
		format.TermPostings{Key: "prefix", Surfaces: []string{"prefix", "unrelated", "pre猫"}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 32, Runs: []format.Run{
				{Weight: 16, Flags: format.VariantFlag, Surface: 2, Positions: []uint32{4}},
				{Weight: 24, Positions: []uint32{1}},
				{Weight: 48, Surface: 1, Positions: []uint32{2}},
				{Weight: 96, Flags: format.VariantFlag, Positions: []uint32{0}},
			}},
		}},
	)
	defer m.e.end(nil)
	// Three prefix runes / four surface runes gives 12 (inverse) and 6 (variant).
	characterizationUnits(t, m, clause{words: []analysis.QueryWord{characterizationWord("pre")}, prefix: "pre"}, []map[uint32]map[uint32]hit{
		{7: {0: {value: 12}, 1: {value: 12}, 2: {value: 24}, 3: {value: 12}, 4: {variant: true, value: 6}},
			0xffffffff: {1: {value: 24}}},
	})
	if _, ok := m.terms["prefix"]; ok {
		t.Fatal("forward prefix term retained")
	}
	if m.terms["pre"] == nil || m.terms["pr"] == nil {
		t.Fatal("exact or inverse term missing")
	}
	if !reflect.DeepEqual(m.words, map[uint32]uint32{7: 32, 0xffffffff: 32}) {
		t.Fatalf("word counts: %v", m.words)
	}
}

func TestMatcherCharacterizationLatePrefixWordCount(t *testing.T) {
	m := characterizationMatcher(t,
		format.TermPostings{Key: "pre", Surfaces: []string{"pre"}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 32, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}},
		}},
		format.TermPostings{Key: "prefix", Surfaces: []string{"prefix"}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 31, Runs: []format.Run{{Weight: 24, Positions: []uint32{1}}}},
		}},
	)
	m.e.opt.CacheBytes = 1 << 20
	got, err := m.units(context.Background(), clause{words: []analysis.QueryWord{characterizationWord("pre")}, prefix: "pre"})
	if CodeOf(err) != CodeInconsistent || got != nil {
		t.Fatalf("late conflicting count: units %v, error %v", got, err)
	}
	if m.words[7] != 32 || m.terms["pre"] == nil {
		t.Fatal("failure preceded exact matching")
	}
	if _, ok := m.terms["prefix"]; ok {
		t.Fatal("failed prefix term retained")
	}
	boundaryRollback(t, m.e, err)
}

func TestMatcherCharacterizationRepeatedWords(t *testing.T) {
	m := characterizationMatcher(t, format.TermPostings{Key: "echo", Surfaces: []string{"echo"}, Docs: []format.DocPosting{
		{DocDelta: 7, WordCount: 32, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 1, 1, 3}}}},
		{DocDelta: 0xfffffff8, WordCount: 32, Runs: []format.Run{{Weight: 12, Positions: []uint32{3, 2}}}},
	}})
	defer m.e.end(nil)
	w := characterizationWord("echo")
	characterizationUnits(t, m, clause{words: []analysis.QueryWord{w, w}}, []map[uint32]map[uint32]hit{
		{7: {0: {value: 24}, 1: {value: 24}}},
		{7: {1: {value: 24}, 2: {value: 24}}},
	})
	characterizationUnits(t, m, clause{words: []analysis.QueryWord{w, w, w}}, []map[uint32]map[uint32]hit{
		{7: {0: {value: 24}}},
		{7: {1: {value: 24}}},
		{7: {2: {value: 24}}},
	})
	characterizationUnits(t, m, clause{words: []analysis.QueryWord{w}}, []map[uint32]map[uint32]hit{
		{7: {0: {value: 24}, 1: {value: 24}, 2: {value: 24}, 5: {value: 24}},
			0xffffffff: {3: {value: 12}, 5: {value: 12}}},
	})
	if !reflect.DeepEqual(m.words, map[uint32]uint32{7: 32, 0xffffffff: 32}) {
		t.Fatalf("word counts: %v", m.words)
	}
}
