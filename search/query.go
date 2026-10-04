package search

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// clause is a plain word, a prefix word or a phrase (TSURI-009.1).
type clause struct {
	words  []analysis.QueryWord
	prefix string // folded prefix of a prefix word
}

// parseQuery splits a query into clauses.
func parseQuery(query, profile string) []clause {
	var out []clause
	var phrase []analysis.QueryWord
	inPhrase := false
	var word strings.Builder
	flush := func() {
		raw := word.String()
		word.Reset()
		if raw == "" {
			return
		}
		if inPhrase {
			raw = strings.ReplaceAll(raw, "*", "")
			if ws := analysis.AnalyseQuery(raw, profile); len(ws) > 0 {
				phrase = append(phrase, ws...)
			}
			return
		}
		prefix := strings.HasSuffix(raw, "*")
		raw = strings.TrimRight(raw, "*")
		for _, w := range analysis.AnalyseQuery(raw, profile) {
			c := clause{words: []analysis.QueryWord{w}}
			if prefix {
				c.prefix = analysis.Fold(w.Terms[0].Surface)
			}
			out = append(out, c)
		}
	}
	endPhrase := func() {
		switch len(phrase) {
		case 0:
		case 1:
			out = append(out, clause{words: phrase})
		default:
			out = append(out, clause{words: phrase})
		}
		phrase = nil
	}
	for _, r := range query {
		switch {
		case r == '"':
			flush()
			if inPhrase {
				endPhrase()
			}
			inPhrase = !inPhrase
		case unicode.Is(unicode.White_Space, r):
			flush()
		default:
			word.WriteRune(r)
		}
	}
	flush()
	if inPhrase {
		endPhrase()
	}
	return out
}

// hit is the counted occurrence at one document position.
type hit struct {
	variant bool
	value   float64 // weight × factor
}

func better(a, b hit) bool {
	if a.variant != b.variant {
		return !a.variant
	}
	return a.value > b.value
}

// hits maps document → position → counted occurrence.
type hits map[uint32]map[uint32]hit

func (h hits) add(doc, pos uint32, x hit) {
	m := h[doc]
	if m == nil {
		m = map[uint32]hit{}
		h[doc] = m
	}
	if old, ok := m[pos]; !ok || better(x, old) {
		m[pos] = x
	}
}

// matcher accumulates hits and the word counts seen in postings.
type matcher struct {
	e     *Engine
	lang  format.LanguageRoot
	words map[uint32]uint32
	terms map[string]*format.TermPostings
}

func (m *matcher) term(ctx context.Context, key string) (*format.TermPostings, error) {
	if tp, ok := m.terms[key]; ok {
		return tp, nil
	}
	tp, err := m.e.term(ctx, m.lang, key)
	if err != nil {
		return nil, err
	}
	if err := m.record(key, tp); err != nil {
		return nil, err
	}
	return tp, nil
}

// record caches a term's postings and its documents' word counts, which
// every postings entry for a document must agree on (TSURI-006.13).
func (m *matcher) record(key string, tp *format.TermPostings) error {
	m.terms[key] = tp
	if tp == nil {
		return nil
	}
	var id uint32
	for _, d := range tp.Docs {
		id += d.DocDelta
		if w, ok := m.words[id]; ok && w != d.WordCount {
			return inconsistent("postings", "term %q gives document %d %d words, another term %d", key, id, d.WordCount, w)
		}
		m.words[id] = d.WordCount
	}
	return nil
}

func factorFor(variant bool) float64 {
	if variant {
		return 0.5
	}
	return 1
}

// exact returns the hits of a word as an exact word (TSURI-003.10).
func (m *matcher) exact(ctx context.Context, w analysis.QueryWord, into hits) error {
	seen := map[string]bool{}
	for _, t := range w.Terms {
		if t.Kind == analysis.KindCompound || seen[t.Key] {
			continue
		}
		seen[t.Key] = true
		tp, err := m.term(ctx, t.Key)
		if err != nil || tp == nil {
			if err != nil {
				return err
			}
			continue
		}
		var id uint32
		for _, d := range tp.Docs {
			id += d.DocDelta
			for _, r := range d.Runs {
				v := t.Variant || r.Flags&format.VariantFlag != 0
				x := hit{variant: v, value: float64(r.Weight) * factorFor(v)}
				var pos uint32
				for _, delta := range r.Positions {
					pos += delta
					into.add(id, pos, x)
				}
			}
		}
	}
	return nil
}

// prefixed adds the hits of a prefix word beyond its exact hits
// (TSURI-009.5 and TSURI-009.7).
func (m *matcher) prefixed(ctx context.Context, prefix string, into hits) error {
	p := float64(utf8.RuneCountInString(prefix))
	addAll := func(tp *format.TermPostings, inverse bool) {
		var id uint32
		for _, d := range tp.Docs {
			id += d.DocDelta
			for _, r := range d.Runs {
				s := analysis.Fold(tp.Surfaces[r.Surface])
				var f float64
				switch {
				case strings.HasPrefix(s, prefix):
					f = p / float64(utf8.RuneCountInString(s))
				case inverse:
					continue
				default:
					f = p / float64(utf8.RuneCountInString(tp.Key))
				}
				v := r.Flags&format.VariantFlag != 0
				x := hit{variant: v, value: float64(r.Weight) * f * factorFor(v)}
				var pos uint32
				for _, delta := range r.Positions {
					pos += delta
					into.add(id, pos, x)
				}
			}
		}
	}
	tps, err := m.e.prefixTerms(ctx, m.lang, prefix)
	if err != nil {
		return err
	}
	for _, tp := range tps {
		if _, ok := m.terms[tp.Key]; !ok {
			if err := m.record(tp.Key, tp); err != nil {
				return err
			}
		}
		addAll(tp, false)
	}
	// Inverse-prefix lookup: keys that are proper prefixes of the prefix.
	for i := range prefix {
		if i == 0 {
			continue
		}
		tp, err := m.term(ctx, prefix[:i])
		if err != nil {
			return err
		}
		if tp != nil {
			addAll(tp, true)
		}
	}
	return nil
}

// units returns one hits map per scored word of the clause.
func (m *matcher) units(ctx context.Context, c clause) ([]hits, error) {
	if len(c.words) == 1 {
		h := hits{}
		if err := m.exact(ctx, c.words[0], h); err != nil {
			return nil, err
		}
		if c.prefix != "" {
			if err := m.prefixed(ctx, c.prefix, h); err != nil {
				return nil, err
			}
		}
		return []hits{h}, nil
	}
	all := make([]hits, len(c.words))
	for i, w := range c.words {
		all[i] = hits{}
		if err := m.exact(ctx, w, all[i]); err != nil {
			return nil, err
		}
	}
	// Keep only positions that belong to a phrase match (TSURI-009.8/9).
	out := make([]hits, len(c.words))
	for i := range out {
		out[i] = hits{}
	}
	for doc, first := range all[0] {
		for p := range first {
			ok := true
			for i := 1; i < len(all) && ok; i++ {
				_, ok = all[i][doc][p+uint32(i)]
			}
			if !ok {
				continue
			}
			for i := range all {
				out[i].add(doc, p+uint32(i), all[i][doc][p+uint32(i)])
			}
		}
	}
	return out, nil
}

// prefixTerms returns every term whose key starts with prefix, loading
// only leaves whose range intersects those keys (TSURI-009.6).
func (e *Engine) prefixTerms(ctx context.Context, lang format.LanguageRoot, prefix string) ([]*format.TermPostings, error) {
	if lang.Postings == (format.Descriptor{}) {
		return nil, nil
	}
	t := tree{leaf: format.KindPostings, profile: lang.Profile}
	intersects := func(en format.DirEntry) bool {
		return en.High >= prefix && (en.Low < prefix || strings.HasPrefix(en.Low, prefix))
	}
	var out []*format.TermPostings
	var walk func(d format.Descriptor, parent *format.DirEntry, depth int) error
	walk = func(d format.Descriptor, parent *format.DirEntry, depth int) error {
		if depth > 16 {
			return inconsistent(d.Path(), "directory deeper than 16 levels")
		}
		r, err := e.load(ctx, d, e.checkDir(t, parent))
		if err != nil {
			return err
		}
		for _, en := range r.(*format.Directory).Entries {
			if !intersects(en) {
				continue
			}
			if en.Kind == format.KindDirectory {
				en := en
				if err := walk(en.Descriptor(), &en, depth+1); err != nil {
					return err
				}
				continue
			}
			leaf, err := e.load(ctx, en.Descriptor(), e.checkLeaf(t, en))
			if err != nil {
				return err
			}
			terms := leaf.(*format.PostingsLeaf).Terms
			for i := sort.Search(len(terms), func(i int) bool { return terms[i].Key >= prefix }); i < len(terms) && strings.HasPrefix(terms[i].Key, prefix); i++ {
				out = append(out, &terms[i])
			}
		}
		return nil
	}
	// Call walk before reading out: Go leaves the order of the two in one
	// return statement unspecified, and TinyGo reads out first.
	err := walk(lang.Postings, nil, 0)
	return out, err
}

type scored struct {
	score     float64
	positions map[uint32]bool
	units     int
}

// rank scores units with BM25 (TSURI-009.10) and keeps documents that
// match every unit.
func rank(units []hits, lang format.LanguageRoot, words map[uint32]uint32) map[uint32]*scored {
	docs := map[uint32]*scored{}
	avg := float64(lang.TotalWords) / float64(lang.Documents)
	for _, u := range units {
		n := float64(len(u))
		idf := math.Log(1 + (float64(lang.Documents)-n+0.5)/(n+0.5))
		for id, positions := range u {
			var tf float64
			ds := docs[id]
			if ds == nil {
				ds = &scored{positions: map[uint32]bool{}}
				docs[id] = ds
			}
			for p, h := range positions {
				tf += h.value / BodyWeight
				ds.positions[p] = true
			}
			norm := K1 * (1 - B + B*float64(words[id])/avg)
			ds.score += idf * tf * (K1 + 1) / (tf + norm)
			ds.units++
		}
	}
	for id, ds := range docs {
		if ds.units != len(units) {
			delete(docs, id)
		}
	}
	return docs
}
