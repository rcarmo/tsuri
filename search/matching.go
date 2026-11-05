package search

import (
	"cmp"
	"context"
	"slices"
	"sort"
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
type matchUnit struct {
	occurrences []occurrence
	docs        map[uint32][]occurrence
}
type fieldMatchStep struct {
	Need  *Need
	Done  bool
	Units []matchUnit
}

// fieldMatcher borrows its outer request and at most one terms leaf and one
// posting chunk. Only that outer request can admit the objects it has loaded.
type fieldMatcher struct {
	q               *objectRequest
	profile         string
	field           format.Field
	root            format.Root // the profile's shared terms tree
	clause          matchClause
	words           *map[uint32]uint32
	word, job, row  int
	jobs            []routeSpan
	exact           map[string]bool // key -> query variant; primary keys take precedence
	terms, postings *routeCursor
	leaf            *format.TermLeaf
	current         *format.Term
	units           []matchUnit
	need            *Need
	done            bool
	terminal        error
	path            string
}

func newFieldMatcher(ctx context.Context, q *objectRequest, profile string, root format.Root, field format.Field, cl matchClause, words *map[uint32]uint32) (*fieldMatcher, error) {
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
	if words == nil {
		words = new(map[uint32]uint32)
	}
	c := &fieldMatcher{q: q, profile: profile, field: field, root: root, clause: owned, words: words, units: make([]matchUnit, len(cl.words)), path: q.e.head.Manifest.Path}
	if q.matchers == nil {
		q.matchers = map[*fieldMatcher]struct{}{}
	}
	q.matchers[c] = struct{}{}
	return c, nil
}
func (c *fieldMatcher) release() {
	c.terms, c.postings, c.leaf, c.current = nil, nil, nil, nil
	c.units, c.jobs, c.exact, c.words, c.need = nil, nil, nil, nil, nil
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
		k := format.TermKey(key, c.field.Name)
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
				k := format.TermKey(key, c.field.Name)
				c.jobs = append(c.jobs, routeSpan{Low: &k, High: &k})
			}
		}
	}
	c.job = 0
	c.row = 0
}
func (c *fieldMatcher) context(key string) format.Context {
	field := c.field.Name
	if key == "" {
		field = "" // the terms tree spans every field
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
			if err = c.consume(ctx, c.current.Key, s.Leaf.(*format.PostingChunk).Postings); err != nil {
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
			if term.Field != c.field.Name {
				continue
			}
			if span.Prefix != "" {
				if !strings.HasPrefix(term.Key, span.Prefix) {
					continue
				}
				if _, ok := c.exact[term.Key]; ok {
					continue
				} // exact route already counted it
			} else if term.TreeKey().Text != span.Low.Text {
				continue
			}
			if term.DF > c.field.Documents {
				return c.fail(failure(c.path, CodeInconsistent, "term DF exceeds field documents"))
			}
			if term.Body.Chunked {
				route, err := newRoute(ctx, c.q, tree.Collection{Role: format.RolePostings, Context: c.context(term.Key)}, term.Body.Root, routeSpan{})
				if err != nil {
					return c.fail(err)
				}
				c.current = term
				c.postings = route
				continue
			}
			if err := c.consume(ctx, term.Key, term.Body.Postings); err != nil {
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
			c.prepareWord()
		}
		if c.job == len(c.jobs) {
			unit, err := finishMatchUnit(ctx, c.q, c.units[c.word].occurrences)
			if err != nil {
				return c.fail(wrap(c.path, err))
			}
			c.units[c.word] = unit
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
func (c *fieldMatcher) consume(ctx context.Context, key string, rows []format.Posting) error {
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
	// Keep the first block's reservation in the shared field state so later
	// matchers retain its lengths. Sparse IDs never determine capacity.
	if len(*c.words) == 0 {
		*c.words = make(map[uint32]uint32, len(rows))
	}
	var previousSurfaces []string
	var factors []float64
	var id uint32
	for _, row := range rows {
		if err := c.q.guard(ctx); err != nil {
			return wrap(c.path, err)
		}
		id += row.DocDelta
		if n, ok := (*c.words)[id]; ok && n != row.WordCount {
			return failure(c.path, CodeInconsistent, "posting word counts disagree within field")
		}
		(*c.words)[id] = row.WordCount
		if !exact && (factors == nil || !slices.Equal(previousSurfaces, row.Surfaces)) {
			factors = slices.Grow(factors[:0], len(row.Surfaces))[:len(row.Surfaces)]
			previousSurfaces = row.Surfaces
			p := c.clause.prefix
			for i, surface := range row.Surfaces {
				folded := analysis.Fold(surface)
				switch {
				case strings.HasPrefix(folded, p):
					factors[i] = float64(utf8.RuneCountInString(p)) / float64(utf8.RuneCountInString(folded))
				case strings.HasPrefix(key, p):
					factors[i] = float64(utf8.RuneCountInString(p)) / float64(utf8.RuneCountInString(key))
				default:
					factors[i] = -1
				}
			}
		}
		for _, run := range row.Runs {
			factor := 1.0
			if !exact {
				factor = factors[run.Surface]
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
				c.units[c.word].occurrences = append(c.units[c.word].occurrences, occurrence{doc: id, position: pos, value: float64(run.Weight) * factor, variant: variant})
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
	u := matchUnit{occurrences: raw, docs: make(map[uint32][]occurrence, count)}
	for start := 0; start < len(raw); {
		end := start + 1
		for end < len(raw) && raw[end].doc == raw[start].doc {
			end++
		}
		u.docs[raw[start].doc] = raw[start:end:end]
		start = end
	}
	return u
}
func finishMatchUnit(ctx context.Context, q *objectRequest, raw []occurrence) (matchUnit, error) {
	slices.SortFunc(raw, func(a, b occurrence) int {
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
	})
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
func phraseMatches(ctx context.Context, q *objectRequest, all []matchUnit) ([]matchUnit, error) {
	complete := func(first occurrence) bool {
		if uint64(first.position)+uint64(len(all)-1) > uint64(^uint32(0)) {
			return false
		}
		for i := 1; i < len(all); i++ {
			if _, ok := lookupOccurrence(all[i].docs[first.doc], first.position+uint32(i)); !ok {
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
			value, _ := lookupOccurrence(all[i].docs[h.doc], h.position+uint32(i))
			out[i].occurrences = append(out[i].occurrences, value)
		}
	}
	for i := range out {
		out[i] = unitViews(out[i].occurrences)
	}
	return out, nil
}
