package build

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

var vocabulary = strings.Fields("heron egret kingfisher marsh reeds stream river boat harbour lighthouse tide gull cormorant pier")

func upsert(t *testing.T, key, lang string, words []string) Change {
	t.Helper()
	html := fmt.Sprintf(`<html lang=%q><body><p>%s</p></body></html>`, lang, strings.Join(words, " "))
	e, err := analysis.ExtractHTML(key, []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	return Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: key, Extraction: e}}
}

// site applies a plan as if published.
type site struct {
	st    *state.State
	files map[string][]byte
}

func (s *site) apply(t *testing.T, changes []Change) *Plan {
	t.Helper()
	sink := MemorySink{}
	before, _ := state.Marshal(s.st)
	p, err := Prepare(context.Background(), s.st, changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := state.Marshal(s.st); !bytes.Equal(before, after) {
		t.Fatal("Prepare changed its input state")
	}
	if p.Unchanged {
		if len(sink) != 0 || p.Head != nil || p.Candidate != nil {
			t.Fatalf("unchanged plan carries output: %d staged, head %v", len(sink), p.Head != nil)
		}
		return p
	}
	for k, b := range sink {
		s.files[k] = b
	}
	s.files["head.json"] = p.Head
	s.st = p.Candidate
	if _, err := search.Verify(context.Background(), &search.MapFetcher{Files: s.files}); err != nil {
		t.Fatalf("revision %d: %v", p.Revision, err)
	}
	return p
}

func (s *site) results(t *testing.T, word string) string {
	t.Helper()
	e, err := search.Open(context.Background(), &search.MapFetcher{Files: s.files})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, profile := range []string{"en", "pt"} {
		rs, err := e.Search(context.Background(), word, profile)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			resolved, err := e.ResolveReference(context.Background(), r.Reference())
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s:%s:%.9f", profile, resolved.URL, r.Score))
		}
	}
	// Fresh lineages may assign different IDs, so compare URL/score membership.
	sort.Strings(out)
	return strings.Join(out, " ")
}

func newSite(opt state.Options) *site {
	return &site{st: state.New("test", Defaults(opt)), files: map[string][]byte{}}
}

// TestIncrementalMatchesFullBuild applies a deterministic sequence of
// edits, removals and profile changes and compares every query against a
// fresh build of the live records.
func TestIncrementalMatchesFullBuild(t *testing.T) {
	opt := state.Options{LeafBytes: 40, DocsPerLeaf: 3, Fanout: 2}
	inc := newSite(opt)
	nonEmpty := 0
	defer func() { t.Logf("non-empty comparisons: %d; en bounds %d", nonEmpty, len(inc.st.Bounds["en"])) }()
	live := map[string]Change{}
	seed := uint32(7)
	next := func(n int) int { seed = seed*1103515245 + 12345; return int(seed>>16) % n }
	for step := 0; step < 25; step++ {
		var changes []Change
		for i := 0; i < 1+next(4); i++ {
			key := fmt.Sprintf("k%d", next(10))
			if next(5) == 0 && len(live) > 1 {
				changes = append(changes, Change{Remove: key})
				delete(live, key)
				continue
			}
			var words []string
			for j := 0; j < 2+next(5); j++ {
				words = append(words, vocabulary[next(len(vocabulary))])
			}
			lang := "en"
			if next(4) == 0 {
				lang = "pt"
			}
			c := upsert(t, key, lang, words)
			changes = append(changes, c)
			live[key] = c
		}
		if len(live) == 0 {
			continue
		}
		inc.apply(t, changes)
		full := newSite(opt)
		var all []Change
		for _, c := range live {
			all = append(all, c)
		}
		full.apply(t, all)
		for _, w := range vocabulary {
			if a := inc.results(t, w); a != "" {
				nonEmpty++
			}
			if a, b := inc.results(t, w), full.results(t, w); a != b {
				t.Fatalf("step %d, %q: incremental %q, full %q", step, w, a, b)
			}
		}
	}
	if len(inc.st.Bounds["en"]) < 2 {
		t.Fatalf("no leaf ever split: bounds %v", inc.st.Bounds["en"])
	}
}

func TestBoundsPersistAndIDsAreStable(t *testing.T) {
	s := newSite(state.Options{LeafBytes: 1})
	s.apply(t, []Change{upsert(t, "b", "en", []string{"heron", "egret"}), upsert(t, "a", "en", []string{"marsh"})})
	if s.st.IDs["a"] != 0 || s.st.IDs["b"] != 1 {
		t.Fatalf("IDs %v, want ascending key order", s.st.IDs)
	}
	bounds := append([]string(nil), s.st.Bounds["en"]...)
	s.apply(t, []Change{{Remove: "a"}})
	s.apply(t, []Change{upsert(t, "a", "en", []string{"tide"})})
	if s.st.IDs["a"] != 0 {
		t.Fatalf("a re-added with ID %d", s.st.IDs["a"])
	}
	for _, b := range bounds {
		if s.st.Range("en", b) != b {
			t.Fatalf("bound %q lost: %v", b, s.st.Bounds["en"])
		}
	}
}

func TestProfileChangeRemovesEmptyRoot(t *testing.T) {
	s := newSite(state.Options{})
	s.apply(t, []Change{upsert(t, "a", "en", []string{"heron"}), upsert(t, "b", "en", []string{"heron"})})
	p := s.apply(t, []Change{upsert(t, "a", "pt", []string{"garça"})})
	if _, ok := s.st.Postings["en"]; !ok {
		t.Fatal("en root lost while b is live")
	}
	if strings.Contains(s.results(t, "heron"), "/a") {
		t.Fatal("a still matches its old profile")
	}
	s.apply(t, []Change{upsert(t, "b", "pt", []string{"barco"})})
	if _, ok := s.st.Postings["en"]; ok {
		t.Fatal("empty en root kept")
	}
	if len(p.Obsolete) == 0 {
		t.Fatal("no obsolete paths after an edit")
	}
}

func TestUnchangedAndRejectedChanges(t *testing.T) {
	s := newSite(state.Options{})
	a := upsert(t, "a", "en", []string{"heron"})
	s.apply(t, []Change{a})
	if p := s.apply(t, []Change{a}); !p.Unchanged || p.Counters.DocumentsSkipped != 1 {
		t.Fatalf("identical upsert: %+v", p)
	}
	if p := s.apply(t, []Change{{Remove: "missing"}}); !p.Unchanged {
		t.Fatal("removing an unknown key changed the generation")
	}
	dup := upsert(t, "b", "en", []string{"gull"})
	dup.Upsert.URL = "/a"
	for name, changes := range map[string][]Change{
		"duplicate URL":   {dup},
		"empty":           {{Remove: "a"}},
		"empty key":       {{Upsert: &Upsert{URL: "/x"}}},
		"no URL":          {{Upsert: &Upsert{SourceKey: "x"}}},
		"upsert and drop": {{Upsert: a.Upsert, Remove: "a"}},
	} {
		if _, err := Prepare(context.Background(), s.st, changes, MemorySink{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Last change wins.
	p := s.apply(t, []Change{{Remove: "a"}, upsert(t, "a", "en", []string{"tide"})})
	if p.Unchanged || !strings.Contains(s.results(t, "tide"), "/a") {
		t.Fatal("last change did not win")
	}
}

func TestIDExhaustion(t *testing.T) {
	st := state.New("test", Defaults(state.Options{}))
	st.NextID = math.MaxUint32
	p, err := Prepare(context.Background(), st, []Change{upsert(t, "a", "en", []string{"heron"})}, MemorySink{})
	if err != nil || p.Candidate.IDs["a"] != math.MaxUint32 || !p.Candidate.Exhausted {
		t.Fatalf("last ID: %v", err)
	}
	if _, err := Prepare(context.Background(), p.Candidate, []Change{upsert(t, "b", "en", []string{"gull"})}, MemorySink{}); err == nil {
		t.Fatal("allocated past the last ID")
	}
}

func TestPrepareRejectsInvalidState(t *testing.T) {
	ctx := context.Background()
	base := newSite(state.Options{})
	base.apply(t, []Change{upsert(t, "a", "en", []string{"heron", "tide"}), upsert(t, "b", "en", []string{"gull"})})
	cases := map[string]func(s *state.State){
		"bounds without empty key": func(s *state.State) { s.Bounds["en"] = []string{"z"} },
		"docs per leaf 2^32":       func(s *state.State) { s.Options.DocsPerLeaf = 1 << 32 },
		"fanout past limit":        func(s *state.State) { s.Options.Fanout = state.MaxFanout + 1 },
		"no live documents":        func(s *state.State) { s.Docs = map[uint32]*state.Doc{} },
	}
	for name, mutate := range cases {
		s := base.st.Clone()
		mutate(s)
		if _, err := Prepare(ctx, s, []Change{upsert(t, "c", "en", []string{"zebra"})}, MemorySink{}); CodeOf(err) != CodeInvalidState {
			t.Errorf("%s: %v", name, err)
		}
	}
	last := base.st.Clone()
	last.Revision = math.MaxUint64
	if _, err := Prepare(ctx, last, []Change{upsert(t, "c", "en", []string{"pier"})}, MemorySink{}); CodeOf(err) != CodeRevisionExhausted {
		t.Errorf("last revision: %v", err)
	}
	if _, err := Prepare(ctx, base.st, []Change{{Remove: "a"}, {Remove: "b"}}, MemorySink{}); CodeOf(err) != CodeEmptyGeneration {
		t.Errorf("removing every document: %v", err)
	}
}

func TestCheckPostingsBindsAnalyses(t *testing.T) {
	s := newSite(state.Options{LeafBytes: 40, Fanout: 2})
	s.apply(t, []Change{upsert(t, "a", "en", []string{"heron", "tide", "gull"}), upsert(t, "b", "en", []string{"marsh", "reeds"})})
	all := func(string) bool { return true }
	if err := CheckPostings(s.st, all); err != nil {
		t.Fatalf("consistent state: %v", err)
	}
	if _, _, _, err := Check(s.st); err != nil {
		t.Fatalf("consistent state: %v", err)
	}
	tampered := s.st.Clone()
	for _, d := range tampered.Docs {
		d.Analysis.Terms[0].Weight++
		break
	}
	if err := CheckPostings(tampered, all); CodeOf(err) != CodeInvalidState {
		t.Fatalf("analysis disagreeing with postings: %v", err)
	}
	missing := s.st.Clone()
	for pr, m := range missing.Postings {
		for b := range m {
			delete(missing.Postings[pr], b)
			break
		}
	}
	if err := CheckPostings(missing, func(string) bool { return false }); CodeOf(err) != CodeInvalidState {
		t.Fatalf("range without its leaf: %v", err)
	}
}

func fieldPage(t *testing.T, key, lang, body string) Change {
	t.Helper()
	e, err := analysis.ExtractHTML(key, []byte(fmt.Sprintf(`<html lang=%q><body>%s</body></html>`, lang, body)))
	if err != nil {
		t.Fatal(err)
	}
	return Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Extraction: e}}
}

// Live profiles retain filters even when they have no searchable tokens.
func TestFilterTreeIncludesTermlessProfiles(t *testing.T) {
	s := &site{st: state.New("f", state.Options{LeafBytes: 1, Fanout: 3}), files: map[string][]byte{}}
	s.apply(t, []Change{upsert(t, "a", "en", []string{"heron"}), fieldPage(t, "img", "pt", `<img data-tsuri-filter="tag:photo" src="x.png">`)})
	if len(s.st.Filters["pt"]) != 1 {
		t.Fatalf("termless pt lost photo filter: %v", s.st.Filters["pt"])
	}
	s.apply(t, []Change{fieldPage(t, "b", "pt", `<p data-tsuri-filter="tag:river">Rio</p>`)})
	if got := len(s.st.Filters["pt"]); got != 2 {
		t.Fatalf("pt filter leaves after postings appear: %d, want photo and river", got)
	}
	s.apply(t, []Change{{Remove: "b"}})
	if len(s.st.Filters["pt"]) != 1 {
		t.Fatalf("termless pt lost filter after removing last postings: %v", s.st.Filters)
	}
	if err := CheckPostings(s.st, func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPostingsChecksFilters(t *testing.T) {
	s := &site{st: state.New("f", state.Options{LeafBytes: 1}), files: map[string][]byte{}}
	s.apply(t, []Change{fieldPage(t, "a", "en", `<p data-tsuri-filter="tag:fish">Salmon</p>`), fieldPage(t, "b", "en", `<p data-tsuri-filter="tag:river">River</p>`)})
	all := func(string) bool { return true }
	if err := CheckPostings(s.st, all); err != nil {
		t.Fatal(err)
	}
	if _, _, filters, err := Check(s.st); err != nil || len(filters) != 1 {
		t.Fatalf("filter roots %v, %v", filters, err)
	}
	river := format.FilterKey("tag", "river")
	if !reflect.DeepEqual(s.st.FilterBounds["en"], []string{"", river}) {
		t.Fatalf("filter bounds %q", s.st.FilterBounds["en"])
	}
	swapped := s.st.Clone()
	swapped.Filters["en"][""], swapped.Filters["en"][river] = swapped.Filters["en"][river], swapped.Filters["en"][""]
	if err := CheckPostings(swapped, all); CodeOf(err) != CodeInvalidState {
		t.Fatalf("swapped filter leaves: %v", err)
	}
	missing := s.st.Clone()
	for b := range missing.Filters["en"] {
		delete(missing.Filters["en"], b)
		break
	}
	if err := CheckPostings(missing, func(string) bool { return false }); CodeOf(err) != CodeInvalidState {
		t.Fatalf("missing filter leaf: %v", err)
	}
}

func TestSortTypeConflict(t *testing.T) {
	s := &site{st: state.New("f", state.Options{}), files: map[string][]byte{}}
	s.apply(t, []Change{fieldPage(t, "a", "en", `<p data-tsuri-sort="rank:3">Salmon</p>`)})
	_, err := Prepare(context.Background(), s.st, []Change{fieldPage(t, "b", "en", `<p data-tsuri-sort="rank:high">River</p>`)}, MemorySink{})
	if CodeOf(err) != CodeSortTypeConflict {
		t.Fatalf("conflict: %v", err)
	}
	// The type is free again once no live document has the field.
	s.apply(t, []Change{{Remove: "a"}, fieldPage(t, "b", "en", `<p data-tsuri-sort="rank:high">River</p>`)})
}
