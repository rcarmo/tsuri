package search

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func storageMatcher(prefix string) *fieldMatcher {
	e := &Engine{head: format.Head{Manifest: format.FileRef{Path: "manifest.json", Digest: format.Digest(strings.Repeat("a", 64))}}}
	q := e.startRequest()
	words := map[uint32]uint32{}
	return &fieldMatcher{q: q, words: &words, clause: matchClause{prefix: prefix}, units: make([]matchUnit, 1), exact: map[string]bool{}, path: "manifest.json"}
}

func TestMatcherWordCountReservation(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	rows := make([]format.Posting, 10000)
	for i := range rows {
		rows[i] = format.Posting{DocDelta: 3, WordCount: 7}
	}
	var m *fieldMatcher
	measurement := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			m = storageMatcher("")
			m.exact["heron"] = false
			if err := m.consume(context.Background(), "heron", rows); err != nil {
				b.Fatal(err)
			}
		}
	})
	if len(*m.words) != 10000 || (*m.words)[30000] != 7 {
		t.Fatal("A-SC029-069 lost word counts")
	}
	t.Logf("word recording %d allocations/%d bytes", measurement.AllocsPerOp(), measurement.AllocedBytesPerOp())
	if measurement.AllocedBytesPerOp() > 200000 {
		t.Fatalf("A-SC029-069 word recording%d bytes;want<=200000", measurement.AllocedBytesPerOp())
	}
	if err := m.consume(context.Background(), "other", []format.Posting{{DocDelta: ^uint32(0), WordCount: 9}}); err != nil || (*m.words)[^uint32(0)] != 9 {
		t.Fatal("A-SC029-069 sparse extension", err)
	}
	if err := m.consume(context.Background(), "other", []format.Posting{{DocDelta: 3, WordCount: 8}}); CodeOf(err) != CodeInconsistent || (*m.words)[3] != 7 {
		t.Fatal("A-SC029-069 conflicting length replaced established value", err)
	}
}

func prefixStorageRows(mixed bool) []format.Posting {
	rows := make([]format.Posting, 10000)
	for i := range rows {
		rows[i] = format.Posting{DocDelta: 3, WordCount: 7, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0, 2}}}}
		if mixed {
			rows[i].Surfaces = []string{"héron", "heronry", "tern"}
			rows[i].Runs = []format.Run{{Surface: 0, Weight: 24, Positions: []uint32{0}}, {Surface: 1, Weight: 48, Flags: format.FlagVariant, Positions: []uint32{1}}, {Surface: 2, Weight: 24, Positions: []uint32{2}}}
		}
	}
	return rows
}

func prefixStorageRun(prefix, key string, rows []format.Posting) (matchUnit, error) {
	m := storageMatcher(prefix)
	if err := m.consume(context.Background(), key, rows); err != nil {
		return matchUnit{}, err
	}
	return finishMatchUnit(context.Background(), m.q, m.units[0].occurrences)
}

func checkPrefixStorage(u matchUnit, positions []uint32, weights []float64, variants []bool) bool {
	if len(u.docs) != 10000 || len(u.occurrences) != 10000*len(positions) {
		return false
	}
	for i := 1; i <= 10000; i++ {
		hits := u.docs[uint32(i*3)]
		if len(hits) != len(positions) || cap(hits) != len(positions) {
			return false
		}
		for j, h := range hits {
			if h.doc != uint32(i*3) || h.position != positions[j] || math.Abs(h.value-weights[j]) > 1e-12 || h.variant != variants[j] {
				return false
			}
		}
	}
	return true
}

func TestForwardPrefixPackedStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	rows := prefixStorageRows(false)
	var out matchUnit
	allocs := testing.AllocsPerRun(3, func() {
		var err error
		out, err = prefixStorageRun("her", "heron", rows)
		if err != nil {
			t.Fatal(err)
		}
	})
	if !checkPrefixStorage(out, []uint32{0, 2}, []float64{14.4, 14.4}, []bool{false, false}) {
		t.Fatal("A-SC029-070 exact forward-prefix vector")
	}
	t.Logf("forward prefix %g allocations", allocs)
	if allocs > 11000 {
		t.Fatalf("A-SC029-070 prefix allocations%g;want<=11000", allocs)
	}
	inverse, err := prefixStorageRun("heronry", "heron", rows)
	if err != nil || len(inverse.docs) != 0 {
		t.Fatal("A-SC029-070 inverse invented matches", err)
	}
	out.docs[3][0].value = 99
	out.docs[3] = append(out.docs[3], occurrence{doc: 3, value: 1})
	if math.Abs(out.docs[6][0].value-14.4) > 1e-12 {
		t.Fatal("A-SC029-070 document views alias")
	}
}

func TestPrefixSurfaceFactorReuse(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	rows := prefixStorageRows(true)
	var out matchUnit
	allocs := testing.AllocsPerRun(3, func() {
		var err error
		out, err = prefixStorageRun("her", "her", rows)
		if err != nil {
			t.Fatal(err)
		}
	})
	if !checkPrefixStorage(out, []uint32{0, 1, 2}, []float64{14.4, 48 * (3.0 / 7) * .5, 24}, []bool{false, true, false}) {
		t.Fatal("A-SC029-071 mixed surface vector")
	}
	t.Logf("mixed surface %g allocations", allocs)
	if allocs > 250 {
		t.Fatalf("A-SC029-071 surface allocations%g;want<=250", allocs)
	}
	inverse, err := prefixStorageRun("hero", "her", rows)
	if err != nil || !checkPrefixStorage(inverse, []uint32{0, 1}, []float64{19.2, 48 * (4.0 / 7) * .5}, []bool{false, true}) {
		t.Fatal("A-SC029-071 inverse surface vector", err)
	}
}

func TestMatcherStorageSharedLengthsAndSurfaceChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	m := storageMatcher("hero")
	rows := []format.Posting{
		{DocDelta: 3, WordCount: 7, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}},
		{DocDelta: 3, WordCount: 9, Surfaces: []string{"tern"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}},
		{DocDelta: ^uint32(0) - 6, WordCount: 11, Surfaces: []string{"heronry"}, Runs: []format.Run{{Weight: 48, Positions: []uint32{1}}}},
	}
	if err := m.consume(context.Background(), "her", rows); err != nil {
		t.Fatal(err)
	}
	got := m.units[0].occurrences
	if len(got) != 2 || got[0].doc != 3 || math.Abs(got[0].value-19.2) > 1e-12 || got[1].doc != ^uint32(0) || math.Abs(got[1].value-48*(4.0/7)) > 1e-12 {
		t.Fatalf("A-SC029-071 changed surface reuse: %+v", got)
	}
	words := m.words
	m.release()
	if (*words)[6] != 9 || (*words)[^uint32(0)] != 11 {
		t.Fatal("A-SC029-069 matcher release lost shared lengths")
	}
	next := storageMatcher("hero")
	next.words = words
	if err := next.consume(context.Background(), "her", []format.Posting{{DocDelta: 3, WordCount: 8}}); CodeOf(err) != CodeInconsistent || (*words)[3] != 7 {
		t.Fatal("A-SC029-069 next clause replaced length", err)
	}
}

func TestPrefixStorageReviewedRules(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, tc := range []struct {
		prefix, key, surface string
		flag                 uint8
		exact, variant       bool
		want                 float64
		present              bool
	}{
		{"魚", "魚猫", "魚猫", 0, false, false, 12, true},
		{"her", "her", "héron", 0, false, false, 14.4, true},
		{"hero", "her", "tern", 0, false, false, 0, false},
		{"her", "her", "tern", 0, false, false, 24, true},
		{"her", "her", "héron", format.FlagVariant, false, false, 7.2, true},
		{"her", "her", "héron", format.FlagVariant, true, true, 12, true},
		{"her", "her", "héron", 0, true, false, 24, true},
	} {
		t.Run(tc.prefix+"/"+tc.surface+"/"+string(rune(tc.flag)), func(t *testing.T) {
			m := storageMatcher(tc.prefix)
			if tc.exact {
				m.exact[tc.key] = tc.variant
			}
			rows := []format.Posting{{DocDelta: 7, WordCount: 3, Surfaces: []string{tc.surface}, Runs: []format.Run{{Weight: 24, Flags: tc.flag, Positions: []uint32{0}}}}}
			if err := m.consume(context.Background(), tc.key, rows); err != nil {
				t.Fatal(err)
			}
			got := m.units[0].occurrences
			if tc.present {
				if len(got) != 1 || math.Abs(got[0].value-tc.want) > 1e-12 {
					t.Fatalf("A-SC029-071 rule got%+v want%g", got, tc.want)
				}
			} else if len(got) != 0 {
				t.Fatal("A-SC029-071 inverse rule admitted hit")
			}
			if (*m.words)[7] != 3 {
				t.Fatal("A-SC029-071 excluded surface lost length")
			}
		})
	}
}

func phraseStorageFixture() []matchUnit {
	var a, b []occurrence
	for id := uint32(0); id < 10000; id++ {
		a = append(a, occurrence{doc: id, position: 0, value: 24}, occurrence{doc: id, position: 1, value: 12, variant: true})
		b = append(b, occurrence{doc: id, position: 1, value: 48}, occurrence{doc: id, position: 2, value: 24})
	}
	return []matchUnit{unitViews(a), unitViews(b)}
}

func TestPhrasePackedOutputStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	all := phraseStorageFixture()
	q := storageMatcher("").q
	var out []matchUnit
	allocs := testing.AllocsPerRun(3, func() {
		var err error
		out, err = phraseMatches(context.Background(), q, all)
		if err != nil {
			t.Fatal(err)
		}
	})
	if len(out) != 2 || len(out[0].docs) != 10000 || len(out[1].docs) != 10000 {
		t.Fatal("A-SC029-072 phrase membership")
	}
	for id := uint32(0); id < 10000; id++ {
		for unit := range out {
			hits := out[unit].docs[id]
			if len(hits) != 2 || cap(hits) != 2 {
				t.Fatal("A-SC029-072 phrase view capacity")
			}
			for i, h := range hits {
				want := all[unit].docs[id][i]
				if h != want {
					t.Fatal("A-SC029-072 overlap vector")
				}
			}
		}
	}
	t.Logf("phrase output %g allocations", allocs)
	if allocs > 500 {
		t.Fatalf("A-SC029-072 phrase allocations%g;want<=500", allocs)
	}
	out[0].docs[0][0].value = 1
	out[0].docs[0] = append(out[0].docs[0], occurrence{value: 9})
	if all[0].docs[0][0].value != 24 || out[0].docs[1][0].value != 24 || out[1].docs[0][0].value != 48 {
		t.Fatal("A-SC029-072 phrase storage aliases")
	}
	missing, err := phraseMatches(context.Background(), q, []matchUnit{all[0], unitViews(nil)})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range missing {
		if len(u.docs) != 0 {
			t.Fatal("A-SC029-072 missing unit accepted")
		}
	}
}

func TestPhrasePositionOverflow(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	q := storageMatcher("").q
	all := []matchUnit{unitViews([]occurrence{{doc: 0, position: ^uint32(0), value: 24}}), unitViews([]occurrence{{doc: 0, position: 0, value: 24}})}
	before := append([]occurrence(nil), all[0].occurrences...)
	out, err := phraseMatches(context.Background(), q, all)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range out {
		if len(u.docs) != 0 {
			t.Fatal("A-SC029-072 wrapped phrase")
		}
	}
	if !reflect.DeepEqual(before, all[0].occurrences) {
		t.Fatal("A-SC029-072 overflow mutated input")
	}
	all[0] = unitViews([]occurrence{{doc: 0, position: ^uint32(0) - 1, value: 24}})
	all[1] = unitViews([]occurrence{{doc: 0, position: ^uint32(0), value: 24}})
	out, err = phraseMatches(context.Background(), q, all)
	if err != nil || len(out[0].docs) != 1 {
		t.Fatal("A-SC029-072 valid boundary phrase lost", err)
	}
}

func TestMatcherStorageCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := storageMatcher("her")
	if err := m.consume(ctx, "her", prefixStorageRows(false)); err == nil {
		t.Fatal("cancelled prefix accepted")
	}
	if _, err := phraseMatches(ctx, m.q, phraseStorageFixture()); err == nil {
		t.Fatal("cancelled phrase accepted")
	}
}
