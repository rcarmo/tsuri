package search

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type matchClause struct {
	words  []analysis.QueryWord
	prefix string
}
type occurrence struct {
	doc, position uint32
	value         float64
	variant       bool
}
type docSpan struct {
	doc        uint32
	start, end uint32
}
type summarySource struct {
	profile    string
	fieldIndex uint8
	key        string
	root       format.Root
}
type summaryData struct {
	source  summarySource
	ids     []uint32 // strictly ascending absolute docIDs
	primary []uint32 // borrowed from TermLeaf
	variant []uint32 // borrowed from TermLeaf
}

// matchUnit stores occurrences contiguously with pointer-free sorted docSpans
// (or zero-occurrence summary arrays for chunked terms), avoiding map[uint32][]occurrence.
type matchUnit struct {
	occurrences []occurrence
	spans       []docSpan
	sum         *summaryData
	resolved    map[uint32][]occurrence
}

func (u *matchUnit) docCount() int {
	if u.sum != nil {
		return len(u.sum.ids)
	}
	return len(u.spans)
}

func (u *matchUnit) docAt(idx int) uint32 {
	if u.sum != nil {
		return u.sum.ids[idx]
	}
	return u.spans[idx].doc
}

func (u *matchUnit) hasDoc(id uint32) bool {
	if u.sum != nil {
		_, ok := slices.BinarySearch(u.sum.ids, id)
		return ok
	}
	_, ok := slices.BinarySearchFunc(u.spans, id, func(s docSpan, target uint32) int {
		return cmp.Compare(s.doc, target)
	})
	return ok
}

func (u *matchUnit) docHits(id uint32) []occurrence {
	if u.sum != nil {
		return u.resolved[id]
	}
	i, ok := slices.BinarySearchFunc(u.spans, id, func(s docSpan, target uint32) int {
		return cmp.Compare(s.doc, target)
	})
	if !ok {
		return nil
	}
	sp := u.spans[i]
	return u.occurrences[sp.start:sp.end:sp.end]
}

// weightSumAt advances *cursor monotonically to id in O(1) amortised time.
func (u *matchUnit) weightSumAt(id uint32, cursor *int) (float64, bool) {
	if u.sum != nil {
		ids := u.sum.ids
		c := *cursor
		if c >= len(ids) || ids[c] > id {
			c = 0
		}
		if len(ids)-c > 16 && ids[min(c+8, len(ids)-1)] < id {
			pos, ok := slices.BinarySearch(ids[c:], id)
			*cursor = c + pos
			if !ok {
				return 0, false
			}
			idx := c + pos
			return float64(u.sum.primary[idx]) + 0.5*float64(u.sum.variant[idx]), true
		}
		for c < len(ids) && ids[c] < id {
			c++
		}
		*cursor = c
		if c < len(ids) && ids[c] == id {
			return float64(u.sum.primary[c]) + 0.5*float64(u.sum.variant[c]), true
		}
		return 0, false
	}
	spans := u.spans
	c := *cursor
	if c >= len(spans) || spans[c].doc > id {
		c = 0
	}
	if len(spans)-c > 16 && spans[min(c+8, len(spans)-1)].doc < id {
		pos, ok := slices.BinarySearchFunc(spans[c:], id, func(s docSpan, target uint32) int {
			return cmp.Compare(s.doc, target)
		})
		*cursor = c + pos
		if !ok {
			return 0, false
		}
		sp := spans[c+pos]
		var sum float64
		for _, h := range u.occurrences[sp.start:sp.end] {
			sum += h.value
		}
		return sum, true
	}
	for c < len(spans) && spans[c].doc < id {
		c++
	}
	*cursor = c
	if c < len(spans) && spans[c].doc == id {
		sp := spans[c]
		var sum float64
		for _, h := range u.occurrences[sp.start:sp.end] {
			sum += h.value
		}
		return sum, true
	}
	return 0, false
}

type fieldMatchStep struct {
	Need  *Need
	Done  bool
	Units []matchUnit
}

type fieldMatcher struct {
	q               *objectRequest
	profile         string
	fieldIndex      uint8
	field           format.Field
	root            format.Root
	clause          matchClause
	pages           []format.Page
	allowSummary    bool
	phraseFilterIDs []uint32
	word, job, row  int
	jobs            []routeSpan
	exact           map[string]bool
	terms, postings *routeCursor
	leaf            *format.TermLeaf
	current         *format.Term
	units           []matchUnit
	need            *Need
	done            bool
	terminal        error
	path            string
}

func newFieldMatcher(ctx context.Context, q *objectRequest, profile string, root format.Root, fieldIndex uint8, field format.Field, cl matchClause, pages []format.Page) (*fieldMatcher, error) {
	fail := func(err error) (*fieldMatcher, error) { q.abort(); return nil, wrap(q.e.head.Manifest.Path, err) }
	if err := q.guard(ctx); err != nil {
		return fail(err)
	}
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile}}
	if err := tree.CheckRoot(collection, root); err != nil {
		return fail(err)
	}
	if len(cl.words) == 0 || cl.prefix != "" && len(cl.words) != 1 {
		return fail(failure(q.e.head.Manifest.Path, format.CodeInvalid, "invalid matching clause"))
	}
	if cl.prefix != "" {
		if !utf8.ValidString(cl.prefix) || strings.ContainsRune(cl.prefix, 0) {
			return fail(failure(q.e.head.Manifest.Path, format.CodeInvalid, "invalid term prefix"))
		}
		if err := tree.CheckKey(collection, format.TextKey(cl.prefix)); err != nil {
			return fail(err)
		}
	}
	owned := matchClause{prefix: cl.prefix, words: make([]analysis.QueryWord, len(cl.words))}
	for i, w := range cl.words {
		owned.words[i] = analysis.QueryWord{Terms: append([]analysis.Term(nil), w.Terms...)}
		for j := range owned.words[i].Terms {
			term := &owned.words[i].Terms[j]
			if term.Kind != analysis.KindCompound {
				if !utf8.ValidString(term.Key) || strings.ContainsRune(term.Key, 0) {
					return fail(failure(q.e.head.Manifest.Path, format.CodeInvalid, "invalid term key"))
				}
				if err := tree.CheckKey(collection, format.TextKey(term.Key)); err != nil {
					return fail(err)
				}
			}
		}
	}
	root.Entries = append([]format.Entry(nil), root.Entries...)
	for i, e := range root.Entries {
		root.Entries[i] = cloneRouteEntry(e)
	}
	c := &fieldMatcher{q: q, profile: profile, fieldIndex: fieldIndex, field: field, root: root, clause: owned, pages: pages, units: make([]matchUnit, len(cl.words)), path: q.e.head.Manifest.Path}
	if q.matchers == nil {
		q.matchers = map[*fieldMatcher]struct{}{}
	}
	q.matchers[c] = struct{}{}
	return c, nil
}
func (c *fieldMatcher) release() {
	c.terms, c.postings, c.leaf, c.current = nil, nil, nil, nil
	c.units, c.jobs, c.exact, c.pages, c.need = nil, nil, nil, nil, nil
	c.field = format.Field{}
	c.root = format.Root{}
	c.clause = matchClause{}
	c.done = true
	delete(c.q.matchers, c)
}
func (c *fieldMatcher) fail(err error) (fieldMatchStep, error) {
	c.q.abort()
	c.release()
	c.terminal = err
	return fieldMatchStep{}, err
}
func (c *fieldMatcher) Close() {
	if !c.done {
		_, _ = c.fail(failure(c.path, CodeInconsistent, "field matcher closed"))
	}
}
func (c *fieldMatcher) prepareWord() {
	c.exact = map[string]bool{}
	for _, t := range c.clause.words[c.word].Terms {
		if t.Kind == analysis.KindCompound {
			continue
		}
		previous, ok := c.exact[t.Key]
		c.exact[t.Key] = t.Variant && (!ok || previous)
	}
	var keys []string
	for key := range c.exact {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		k := format.TermKey(key, c.fieldIndex)
		c.jobs = append(c.jobs, routeSpan{Low: &k, High: &k})
	}
	if p := c.clause.prefix; p != "" {
		c.jobs = append(c.jobs, routeSpan{Prefix: p})
		for offset := range p {
			if offset == 0 {
				continue
			}
			key := p[:offset]
			if _, ok := c.exact[key]; !ok {
				k := format.TermKey(key, c.fieldIndex)
				c.jobs = append(c.jobs, routeSpan{Low: &k, High: &k})
			}
		}
	}
	c.job = 0
	c.row = 0
}
func (c *fieldMatcher) context(key string) format.Context {
	field := strconv.FormatUint(uint64(c.fieldIndex), 10)
	if key == "" {
		field = ""
	}
	return format.Context{Analyser: format.Analyser, Profile: c.profile, Field: field, Key: key}
}
func (c *fieldMatcher) waiting(n *Need) fieldMatchStep {
	v := *n
	c.need = &v
	out := v
	return fieldMatchStep{Need: &out}
}
func (c *fieldMatcher) Next(ctx context.Context) (fieldMatchStep, error) {
	if c.terminal != nil {
		return fieldMatchStep{}, c.terminal
	}
	if err := c.q.guard(ctx); err != nil {
		return c.fail(wrap(c.path, err))
	}
	if c.done {
		return fieldMatchStep{Done: true}, nil
	}
	if c.need != nil {
		return c.waiting(c.need), nil
	}
	for {
		if err := c.q.guard(ctx); err != nil {
			return c.fail(wrap(c.path, err))
		}
		if c.postings != nil {
			s, err := c.postings.Next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			if s.Done {
				c.postings = nil
				c.current = nil
				continue
			}
			c.path = s.Descriptor.Path()
			chunk := s.Leaf.(*format.PostingChunk)
			if err = c.consume(ctx, c.current.Key, chunk.Surfaces, chunk.Postings); err != nil {
				return c.fail(err)
			}
			continue
		}
		if c.leaf != nil {
			if c.row == len(c.leaf.Terms) {
				c.leaf = nil
				continue
			}
			term := &c.leaf.Terms[c.row]
			c.row++
			span := c.jobs[c.job]
			if term.Field != c.fieldIndex {
				continue
			}
			if span.Prefix != "" {
				if !strings.HasPrefix(term.Key, span.Prefix) {
					continue
				}
				if _, ok := c.exact[term.Key]; ok {
					continue
				}
			} else if term.TreeKey().Text != span.Low.Text {
				continue
			}
			if term.DF > c.field.Documents {
				return c.fail(failure(c.path, CodeInconsistent, "term DF exceeds field documents"))
			}
			if term.Body.Chunked {
				if c.allowSummary && len(c.clause.words) == 1 && c.clause.prefix == "" && len(c.exact) == 1 && !c.exact[term.Key] {
					if err := c.consumeSummary(ctx, term); err != nil {
						return c.fail(err)
					}
					continue
				}
				pspan := routeSpan{}
				if len(c.phraseFilterIDs) > 0 {
					pspan.IDs = c.phraseFilterIDs
				}
				route, err := newRoute(ctx, c.q, tree.Collection{Role: format.RolePostings, Context: c.context(term.Key)}, term.Body.Root, pspan)
				if err != nil {
					return c.fail(err)
				}
				c.current = term
				c.postings = route
				continue
			}
			if err := c.consume(ctx, term.Key, term.Surfaces, term.Body.Postings); err != nil {
				return c.fail(err)
			}
			continue
		}
		if c.terms != nil {
			s, err := c.terms.Next(ctx)
			if err != nil {
				return c.fail(err)
			}
			if s.Need != nil {
				return c.waiting(s.Need), nil
			}
			if s.Done {
				c.terms = nil
				c.job++
				continue
			}
			c.path = s.Descriptor.Path()
			c.leaf = s.Leaf.(*format.TermLeaf)
			c.row = 0
			continue
		}
		if c.word == len(c.clause.words) {
			out := c.units
			if len(out) > 1 {
				var err error
				out, err = phraseMatches(ctx, c.q, out)
				if err != nil {
					return c.fail(wrap(c.path, err))
				}
			}
			c.release()
			return fieldMatchStep{Done: true, Units: out}, nil
		}
		if c.exact == nil {
			if c.word > 0 {
				prevCount := c.units[c.word-1].docCount()
				if prevCount == 0 {
					// Earlier phrase word matched 0 documents: short-circuit remaining words!
					out := make([]matchUnit, len(c.units))
					c.release()
					return fieldMatchStep{Done: true, Units: out}, nil
				}
				c.phraseFilterIDs = make([]uint32, prevCount)
				for k := 0; k < prevCount; k++ {
					c.phraseFilterIDs[k] = c.units[c.word-1].docAt(k)
				}
			} else {
				c.phraseFilterIDs = nil
			}
			c.prepareWord()
		}
		if c.job == len(c.jobs) {
			if c.units[c.word].sum == nil {
				unit, err := finishMatchUnit(ctx, c.q, c.units[c.word].occurrences)
				if err != nil {
					return c.fail(wrap(c.path, err))
				}
				c.units[c.word] = unit
			}
			c.word++
			c.jobs = nil
			c.exact = nil
			continue
		}
		route, err := newRoute(ctx, c.q, tree.Collection{Role: format.RoleTerms, Context: c.context("")}, c.root, c.jobs[c.job])
		if err != nil {
			return c.fail(err)
		}
		c.terms = route
	}
}

func prefixSurfaceFactor(prefix, key, surface string) float64 {
	folded := analysis.Fold(surface)
	switch {
	case strings.HasPrefix(folded, prefix):
		return float64(utf8.RuneCountInString(prefix)) / float64(utf8.RuneCountInString(folded))
	case strings.HasPrefix(key, prefix):
		return float64(utf8.RuneCountInString(prefix)) / float64(utf8.RuneCountInString(key))
	default:
		return -1
	}
}

func (c *fieldMatcher) consumeSummary(ctx context.Context, term *format.Term) error {
	if err := tree.CheckRoot(tree.Collection{Role: format.RolePostings, Context: c.context(term.Key)}, term.Body.Root); err != nil {
		return wrap(c.path, err)
	}
	n := len(term.Body.SummaryDocs)
	ids := make([]uint32, n)
	var id uint32
	pageCursor := 0
	for i, delta := range term.Body.SummaryDocs {
		if err := c.q.guard(ctx); err != nil {
			return wrap(c.path, err)
		}
		id += delta
		ids[i] = id
		if c.pages != nil {
			for pageCursor < len(c.pages) && c.pages[pageCursor].DocDelta < id {
				pageCursor++
			}
			if pageCursor >= len(c.pages) || c.pages[pageCursor].DocDelta != id || int(c.fieldIndex) >= len(c.pages[pageCursor].Words) || c.pages[pageCursor].Words[c.fieldIndex] == 0 {
				return failure(c.path, CodeInconsistent, "posting ID missing or empty in profile pages")
			}
		}
	}
	c.units[c.word] = matchUnit{
		sum: &summaryData{
			source: summarySource{
				profile:    c.profile,
				fieldIndex: c.fieldIndex,
				key:        term.Key,
				root:       term.Body.Root,
			},
			ids:     ids,
			primary: term.Body.SummaryPrimary,
			variant: term.Body.SummaryVariant,
		},
	}
	return nil
}

func (c *fieldMatcher) consume(ctx context.Context, key string, surfaces []string, rows []format.Posting) error {
	queryVariant, exact := c.exact[key]
	count := 0
	for _, row := range rows {
		if err := c.q.guard(ctx); err != nil {
			return wrap(c.path, err)
		}
		for _, run := range row.Runs {
			count += len(run.Positions)
		}
	}
	c.units[c.word].occurrences = slices.Grow(c.units[c.word].occurrences, count)

	var keyFactor float64
	var surfFactors []float64
	if !exact {
		p := c.clause.prefix
		keyFactor = prefixSurfaceFactor(p, key, key)
		if len(surfaces) > 0 {
			surfFactors = make([]float64, len(surfaces))
			for i, surface := range surfaces {
				surfFactors[i] = prefixSurfaceFactor(p, key, surface)
			}
		}
	}

	var id uint32
	pageCursor := 0
	filterCursor := 0
	for _, row := range rows {
		if err := c.q.guard(ctx); err != nil {
			return wrap(c.path, err)
		}
		id += row.DocDelta
		var maxWords uint32
		if c.pages != nil {
			for pageCursor < len(c.pages) && c.pages[pageCursor].DocDelta < id {
				pageCursor++
			}
			if pageCursor >= len(c.pages) || c.pages[pageCursor].DocDelta != id || int(c.fieldIndex) >= len(c.pages[pageCursor].Words) || c.pages[pageCursor].Words[c.fieldIndex] == 0 {
				return failure(c.path, CodeInconsistent, "posting ID missing or empty in profile pages")
			}
			maxWords = c.pages[pageCursor].Words[c.fieldIndex]
		}
		docStart := len(c.units[c.word].occurrences)
		for _, run := range row.Runs {
			factor := 1.0
			if !exact {
				if run.Surface == 0 {
					factor = keyFactor
				} else {
					factor = surfFactors[run.Surface-1]
				}
				if factor < 0 {
					continue
				}
			}
			variant := run.Flags&format.FlagVariant != 0 || exact && queryVariant
			if variant {
				factor *= 0.5
			}
			var pos uint32
			for _, delta := range run.Positions {
				if err := c.q.guard(ctx); err != nil {
					return wrap(c.path, err)
				}
				pos += delta
				if c.pages != nil && pos >= maxWords {
					return failure(c.path, CodeInconsistent, "posting position exceeds page field length")
				}
				if len(c.phraseFilterIDs) > 0 {
					for filterCursor < len(c.phraseFilterIDs) && c.phraseFilterIDs[filterCursor] < id {
						filterCursor++
					}
					if filterCursor >= len(c.phraseFilterIDs) || c.phraseFilterIDs[filterCursor] != id {
						continue
					}
				}
				c.units[c.word].occurrences = append(c.units[c.word].occurrences, occurrence{doc: id, position: pos, value: float64(run.Weight) * factor, variant: variant})
			}
		}
		if len(c.jobs) == 1 && len(c.exact) == 1 && len(row.Runs) > 1 {
			docSlice := c.units[c.word].occurrences[docStart:]
			if len(docSlice) > 1 {
				slices.SortFunc(docSlice, compareOccurrence)
			}
		}
	}
	return nil
}
func (c *fieldMatcher) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.terminal != nil {
		return c.terminal
	}
	if err := c.q.guard(ctx); err != nil {
		return fail(wrap(n.Path, err))
	}
	if c.done || c.need == nil || *c.need != n {
		return fail(failure(n.Path, CodeInconsistent, "unexpected field matcher supply"))
	}
	var err error
	if c.postings != nil {
		err = c.postings.Supply(ctx, n, raw, fetchErr)
	} else if c.terms != nil {
		err = c.terms.Supply(ctx, n, raw, fetchErr)
	} else {
		return fail(failure(n.Path, CodeInconsistent, "field matcher has no suspended route"))
	}
	c.need = nil
	if err != nil {
		return fail(err)
	}
	return nil
}
func (c *fieldMatcher) run(ctx context.Context) ([]matchUnit, error) {
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return nil, err
		}
		if step.Done {
			return step.Units, nil
		}
		n := *step.Need
		raw, fetchErr := c.q.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return nil, err
		}
	}
}
func unitViews(raw []occurrence) matchUnit {
	count := 0
	for i, hit := range raw {
		if i == 0 || hit.doc != raw[i-1].doc {
			count++
		}
	}
	if count == 0 {
		return matchUnit{occurrences: raw}
	}
	spans := make([]docSpan, 0, count)
	for start := 0; start < len(raw); {
		end := start + 1
		for end < len(raw) && raw[end].doc == raw[start].doc {
			end++
		}
		spans = append(spans, docSpan{doc: raw[start].doc, start: uint32(start), end: uint32(end)})
		start = end
	}
	return matchUnit{occurrences: raw, spans: spans}
}
func compareOccurrence(a, b occurrence) int {
	if n := cmp.Compare(a.doc, b.doc); n != 0 {
		return n
	}
	if n := cmp.Compare(a.position, b.position); n != 0 {
		return n
	}
	if a.variant != b.variant {
		if a.variant {
			return 1
		}
		return -1
	}
	return cmp.Compare(b.value, a.value)
}

func finishMatchUnit(ctx context.Context, q *objectRequest, raw []occurrence) (matchUnit, error) {
	sorted := true
	for i := 1; i < len(raw); i++ {
		if compareOccurrence(raw[i-1], raw[i]) > 0 {
			sorted = false
			break
		}
	}
	if !sorted {
		slices.SortFunc(raw, compareOccurrence)
	}
	n := 0
	for _, h := range raw {
		if err := q.guard(ctx); err != nil {
			return matchUnit{}, err
		}
		if n > 0 && raw[n-1].doc == h.doc && raw[n-1].position == h.position {
			continue
		}
		raw[n] = h
		n++
	}
	return unitViews(raw[:n:n]), nil
}
func lookupOccurrence(raw []occurrence, pos uint32) (occurrence, bool) {
	i := sort.Search(len(raw), func(i int) bool { return raw[i].position >= pos })
	if i < len(raw) && raw[i].position == pos {
		return raw[i], true
	}
	return occurrence{}, false
}
func docSliceMonotonic(u *matchUnit, doc uint32, cursor *int) []occurrence {
	spans := u.spans
	c := *cursor
	for c < len(spans) && spans[c].doc < doc {
		c++
	}
	*cursor = c
	if c < len(spans) && spans[c].doc == doc {
		sp := spans[c]
		return u.occurrences[sp.start:sp.end]
	}
	return nil
}
func phraseMatches(ctx context.Context, q *objectRequest, all []matchUnit) ([]matchUnit, error) {
	cursors := make([]int, len(all))
	complete := func(first occurrence) bool {
		if uint64(first.position)+uint64(len(all)-1) > uint64(^uint32(0)) {
			return false
		}
		for i := 1; i < len(all); i++ {
			if _, ok := lookupOccurrence(docSliceMonotonic(&all[i], first.doc, &cursors[i]), first.position+uint32(i)); !ok {
				return false
			}
		}
		return true
	}
	total := 0
	for _, h := range all[0].occurrences {
		if err := q.guard(ctx); err != nil {
			return nil, err
		}
		if complete(h) {
			total++
		}
	}
	clear(cursors)
	out := make([]matchUnit, len(all))
	for i := range out {
		out[i].occurrences = make([]occurrence, 0, total)
	}
	for _, h := range all[0].occurrences {
		if err := q.guard(ctx); err != nil {
			return nil, err
		}
		if !complete(h) {
			continue
		}
		for i := range out {
			value, _ := lookupOccurrence(docSliceMonotonic(&all[i], h.doc, &cursors[i]), h.position+uint32(i))
			out[i].occurrences = append(out[i].occurrences, value)
		}
	}
	for i := range out {
		out[i] = unitViews(out[i].occurrences)
	}
	return out, nil
}
