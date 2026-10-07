package search

import (
	"context"
	"math"
	"sort"
	"strings"
	"unicode"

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

type positionHit struct {
	value    float64
	position uint32
	variant  bool
}

func (h positionHit) counted() hit { return hit{variant: h.variant, value: h.value} }

// positionHits owns sorted, unique occurrences for one document.
type positionHits []positionHit

func (h positionHits) lookup(pos uint32) (hit, bool) {
	i := sort.Search(len(h), func(i int) bool { return h[i].position >= pos })
	if i < len(h) && h[i].position == pos {
		return h[i].counted(), true
	}
	return hit{}, false
}

func (h positionHits) insert(pos uint32, x hit, maximum bool) positionHits {
	i := len(h)
	if i > 0 && h[i-1].position >= pos {
		i = sort.Search(len(h), func(i int) bool { return h[i].position >= pos })
	}
	if i < len(h) && h[i].position == pos {
		if maximum {
			h[i].value = max(h[i].value, x.value)
		} else if better(x, h[i].counted()) {
			h[i].variant, h[i].value = x.variant, x.value
		}
		return h
	}
	h = append(h, positionHit{})
	copy(h[i+1:], h[i:len(h)-1])
	h[i] = positionHit{position: pos, variant: x.variant, value: x.value}
	return h
}

// hits maps sparse document IDs to compact occurrence storage.
type hits map[uint32]positionHits

func (h hits) add(doc, pos uint32, x hit) {
	h[doc] = h[doc].insert(pos, x, false)
}

func (h hits) addSized(doc, pos uint32, x hit, count int) {
	positions := h[doc]
	if positions == nil {
		positions = make(positionHits, 0, count)
	}
	h[doc] = positions.insert(pos, x, false)
}

// matcher accumulates hits and the word counts seen in postings.
type matcher struct {
	e     *Engine
	lang  format.LanguageRoot
	words map[uint32]uint32
	terms map[string]*format.TermPostings
	hot   map[string]format.PostingsRoot // exact-key identities, never decoded blocks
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
	m.terms[key] = tp
	return tp, nil
}

// record checks document word counts without retaining decoded postings.
// Every postings entry for a document must agree (TSURI-006.13).
func (m *matcher) record(key string, tp *format.TermPostings) error {
	if tp == nil {
		return nil
	}
	if len(m.words) == 0 && len(tp.Docs) != 0 {
		m.words = make(map[uint32]uint32, len(tp.Docs))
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
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{w}})
	c.all[0] = into
	_, err := c.run(ctx)
	return err
}

// prefixed adds forward and inverse prefix hits without exact-word loading.
func (m *matcher) prefixed(ctx context.Context, prefix string, into hits) error {
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{{}}, prefix: prefix})
	c.all[0] = into
	_, err := c.run(ctx)
	return err
}

// units drives the same clause continuation as staged hosts.
func (m *matcher) units(ctx context.Context, c clause) ([]hits, error) {
	return newMatcherCursor(m, c).run(ctx)
}

// visitPrefixTerms consumes matching terms before moving to the next leaf.
// Only intersecting leaves load; callbacks must not retain their terms.
func (e *Engine) visitPrefixTerms(ctx context.Context, lang format.LanguageRoot, prefix string, visit func(*format.TermPostings) error) error {
	cursor := newPrefixCursor(e, lang, prefix)
	defer cursor.close()
	request, transition, owner := e.request, e.transition, e.dataOwner
	live := func() bool {
		return e.request == request && e.transition == transition && e.dataOwner == owner
	}
	for {
		step, err := cursor.next(ctx)
		if err != nil {
			return err
		}
		if !live() {
			return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
		}
		if step.Done {
			return nil
		}
		if step.Need != nil {
			n := *step.Need
			b, fetchErr := e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
			if err := cursor.supply(ctx, n, b, fetchErr); err != nil {
				return err
			}
			continue
		}
		if step.Root != nil {
			blocks := newBlockCursor(e, step.Root)
			err := func() error {
				defer blocks.close()
				for {
					s, err := blocks.next(ctx)
					if err != nil {
						return err
					}
					if !live() {
						return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
					}
					if s.Need != nil {
						n := *s.Need
						b, fetchErr := e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
						if err := blocks.supply(ctx, n, b, fetchErr); err != nil {
							return err
						}
						continue
					}
					if s.Done {
						return nil
					}
					if err := ctx.Err(); err != nil {
						return wrap(lang.Postings.Path(), err)
					}
					if !live() {
						return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
					}
					if err := visit(&s.Leaf.Terms[0]); err != nil {
						return err
					}
					if !live() {
						return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
					}
				}
			}()
			if err != nil {
				return err
			}
			continue
		}
		terms := step.Leaf.Terms
		for i := sort.Search(len(terms), func(i int) bool { return terms[i].Key >= prefix }); i < len(terms) && strings.HasPrefix(terms[i].Key, prefix); i++ {
			if err := ctx.Err(); err != nil {
				return wrap(lang.Postings.Path(), err)
			}
			if !live() {
				return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
			}
			if err := visit(&terms[i]); err != nil {
				return err
			}
			if !live() {
				return inconsistent(lang.Postings.Path(), "prefix visitor request replaced")
			}
		}
	}
}

type scored struct {
	fieldWork *fieldRankWork
	locations []FieldLocation
	bodyWords uint32
	score     float64
	positions positionHits
	units     int
}

// rank scores units with BM25 (TSURI-009.10) and keeps documents that
// match every unit.
func rank(units []hits, lang format.LanguageRoot, words map[uint32]uint32) map[uint32]*scored {
	return rankSelected(units, lang, words, nil)
}

func rankSelected(units []hits, lang format.LanguageRoot, words map[uint32]uint32, selected map[uint32]*fieldRankWork) map[uint32]*scored {
	if len(units) == 0 {
		return map[uint32]*scored{}
	}
	candidates := units[0]
	for _, unit := range units[1:] {
		if len(unit) < len(candidates) {
			candidates = unit
		}
	}
	matches := func(id uint32) bool {
		if selected != nil {
			if _, ok := selected[id]; !ok {
				return false
			}
		}
		for _, unit := range units {
			if _, ok := unit[id]; !ok {
				return false
			}
		}
		return true
	}
	count := 0
	for id := range candidates {
		if matches(id) {
			count++
		}
	}
	docs := make(map[uint32]*scored, count)
	storage := make([]scored, count)
	next := 0
	for id := range candidates {
		if matches(id) {
			docs[id] = &storage[next]
			next++
		}
	}
	if len(units) > 1 {
		total := 0
		for id := range docs {
			for _, unit := range units {
				total += len(unit[id])
			}
		}
		positions := make(positionHits, total)
		offset := 0
		for id, ds := range docs {
			capacity := 0
			for _, unit := range units {
				capacity += len(unit[id])
			}
			ds.positions = positions[offset : offset : offset+capacity]
			offset += capacity
		}
	}
	avg := float64(lang.TotalWords) / float64(lang.Documents)
	for unit, u := range units {
		n := float64(len(u))
		idf := math.Log(1 + (float64(lang.Documents)-n+0.5)/(n+0.5))
		for id, positions := range u {
			var tf float64
			ds := docs[id]
			if ds == nil {
				continue
			}
			if unit == 0 && len(units) == 1 {
				// Matching scratch stays private until results copy it.
				ds.positions = positions
			}
			for _, occurrence := range positions {
				h := occurrence.counted()
				tf += h.value / BodyWeight
				if len(units) > 1 {
					// Excerpts use maximum weight, irrespective of variant status.
					ds.positions = ds.positions.insert(occurrence.position, h, true)
				}
			}
			norm := K1 * (1 - B + B*float64(words[id])/avg)
			ds.score += idf * tf * (K1 + 1) / (tf + norm)
			ds.units++
		}
	}
	for id, ds := range docs {
		if ds.units != len(units) {
			*ds = scored{}
			delete(docs, id)
		}
	}
	return docs
}
