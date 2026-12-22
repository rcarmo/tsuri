package search

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// selectionCursor borrows at most one filter leaf, one nested member chunk and
// one sort leaf. Only named predicate memberships become sparse retained sets.
type selectionCursor struct {
	c             *QueryCursor
	ids           []uint32
	keys          []string
	key           int
	sets          map[string][]uint32
	phase         int // named predicates, facets/listing, typed selection, done
	route, member *routeCursor
	leaf          *format.FilterLeaf
	row           int
	active        *format.Membership
	docs          []uint32
	count, hits   uint64
	last          uint32
	facets        map[string]map[string]int
	selected      []rankedDocument
	sortRoot      *format.SortRoot
	sortLeaf      *format.SortLeaf
	sortRow       int
	sortID        uint32
	maxScore      float64
	candidate     int
	limit         int
}

func newSelection(c *QueryCursor, ids []uint32) *selectionCursor {
	s := &selectionCursor{c: c, ids: ids}
	if len(c.request.Filters) > 0 {
		s.sets = map[string][]uint32{}
		for _, f := range c.request.Filters {
			for _, values := range [][]string{f.Any, f.All, f.None} {
				for _, v := range values {
					s.sets[f.Field+"\x00"+v] = nil
				}
			}
		}
		for k := range s.sets {
			s.keys = append(s.keys, k)
		}
		sort.Strings(s.keys)
	}
	return s
}
func (s *selectionCursor) inconsistent(message string) error {
	return failure(s.c.q.e.head.Manifest.Path, CodeInconsistent, message)
}
func (s *selectionCursor) filterRoute(ctx context.Context, key *string) error {
	span := routeSpan{}
	if key != nil {
		k := format.TextKey(*key)
		span.Low = &k
		span.High = &k
	}
	r, err := newRoute(ctx, s.c.q, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: s.c.profile.Name}}, s.c.profile.Filters, span)
	s.route = r
	return err
}
func containsID(ids []uint32, id uint32) bool {
	i := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
	return i < len(ids) && ids[i] == id
}
func (s *selectionCursor) consume(ctx context.Context, deltas []uint32) error {
	var id uint32
	for _, delta := range deltas {
		if err := s.c.guard(ctx); err != nil {
			return err
		}
		id += delta // decoded chunks have checked, leaf-local ID deltas
		if s.count > 0 && id <= s.last {
			return s.inconsistent("member IDs do not increase across chunks")
		}
		s.last = id
		s.count++
		if s.count > uint64(s.active.Count) {
			return s.inconsistent("membership exceeds declared count")
		}
		if s.phase == 0 {
			s.docs = append(s.docs, id)
		} else if containsID(s.ids, id) {
			s.hits++
		}
	}
	return nil
}
func (s *selectionCursor) completeMembership() error {
	if s.count != uint64(s.active.Count) {
		return s.inconsistent("membership traversal disagrees with count")
	}
	if s.phase == 0 {
		s.sets[s.active.Field+"\x00"+s.active.Value] = s.docs
	} else {
		s.facets[s.active.Field][s.active.Value] = int(s.hits)
	}
	s.active = nil
	s.docs = nil
	s.count = 0
	s.hits = 0
	s.last = 0
	return nil
}

// scan releases each borrowed leaf before advancing its outer route.
func (s *selectionCursor) scan(ctx context.Context) (*Need, bool, error) {
	for {
		if err := s.c.guard(ctx); err != nil {
			return nil, false, err
		}
		if s.active != nil {
			step, err := s.member.Next(ctx)
			if err != nil {
				return nil, false, err
			}
			if step.Need != nil {
				return step.Need, false, nil
			}
			if step.Done {
				s.member = nil
				if err = s.completeMembership(); err != nil {
					return nil, false, err
				}
				continue
			}
			if err = s.consume(ctx, step.Leaf.(*format.MemberChunk).Docs); err != nil {
				return nil, false, err
			}
			continue
		}
		if s.leaf != nil && s.row < len(s.leaf.Memberships) {
			m := &s.leaf.Memberships[s.row]
			s.row++
			if s.phase == 0 && m.Field+"\x00"+m.Value != s.keys[s.key] {
				continue
			}
			if m.Count > s.c.profile.Documents {
				return nil, false, s.inconsistent("membership count exceeds profile documents")
			}
			if s.phase == 1 {
				if s.facets == nil {
					s.facets = map[string]map[string]int{}
				}
				if s.facets[m.Field] == nil {
					s.facets[m.Field] = map[string]int{}
				}
				s.facets[m.Field][m.Value] = 0
				if s.c.valuesOnly {
					s.facets[m.Field][m.Value] = int(m.Count)
					continue
				}
			}
			s.active = m
			if !m.Body.Chunked {
				if err := s.consume(ctx, m.Body.Docs); err != nil {
					return nil, false, err
				}
				if err := s.completeMembership(); err != nil {
					return nil, false, err
				}
				continue
			}
			r, err := newRoute(ctx, s.c.q, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: s.c.profile.Name, Field: m.Field, Value: m.Value}}, m.Body.Root, routeSpan{})
			if err != nil {
				return nil, false, err
			}
			s.member = r
			continue
		}
		s.leaf = nil
		s.row = 0
		step, err := s.route.Next(ctx)
		if err != nil {
			return nil, false, err
		}
		if step.Need != nil {
			return step.Need, false, nil
		}
		if step.Done {
			s.route = nil
			return nil, true, nil
		}
		s.leaf = step.Leaf.(*format.FilterLeaf)
	}
}
func (s *selectionCursor) apply(ctx context.Context) error {
	// Without text, one positive membership union supplies a sparse superset.
	if len(s.c.clauses) == 0 {
		for _, f := range s.c.request.Filters {
			if len(f.All) > 0 {
				s.ids = append([]uint32(nil), s.sets[f.Field+"\x00"+f.All[0]]...)
				break
			}
			if len(f.Any) > 0 {
				for _, v := range f.Any {
					s.ids = append(s.ids, s.sets[f.Field+"\x00"+v]...)
				}
				sort.Slice(s.ids, func(i, j int) bool { return s.ids[i] < s.ids[j] })
				n := 0
				for _, id := range s.ids {
					if n == 0 || id != s.ids[n-1] {
						s.ids[n] = id
						n++
					}
				}
				s.ids = s.ids[:n]
				break
			}
		}
	}
	n := 0
	for _, id := range s.ids {
		if err := s.c.guard(ctx); err != nil {
			return err
		}
		pass := true
		for _, f := range s.c.request.Filters {
			if len(f.Any) > 0 {
				any := false
				for _, v := range f.Any {
					any = any || containsID(s.sets[f.Field+"\x00"+v], id)
				}
				pass = pass && any
			}
			for _, v := range f.All {
				pass = pass && containsID(s.sets[f.Field+"\x00"+v], id)
			}
			for _, v := range f.None {
				pass = pass && !containsID(s.sets[f.Field+"\x00"+v], id)
			}
			if !pass {
				break
			}
		}
		if pass {
			s.ids[n] = id
			n++
		}
	}
	s.ids = s.ids[:n]
	if uint64(n) > uint64(s.c.profile.Documents) {
		return s.inconsistent("filtered matches exceed profile documents")
	}
	s.sets = nil
	return nil
}
func (s *selectionCursor) better(a, b rankedDocument) bool {
	if s.c.request.Sort == nil {
		return betterDocument(a, b)
	}
	if a.present != b.present {
		return a.present
	}
	if a.present {
		cmp := 0
		if s.sortRoot.Type == 0 {
			if a.number < b.number {
				cmp = -1
			} else if a.number > b.number {
				cmp = 1
			}
		} else {
			cmp = strings.Compare(a.text, b.text)
		}
		if cmp != 0 {
			if s.c.request.Sort.Descending {
				return cmp > 0
			}
			return cmp < 0
		}
	}
	return betterTieBreak(a, b)
}
func (s *selectionCursor) keep(ctx context.Context, id uint32, value string, present bool) error {
	score, err := s.c.score(ctx, id)
	if err != nil {
		return err
	}
	if score > s.maxScore {
		s.maxScore = score
	}
	var urlRank uint32
	if page, ok := s.c.lookupPageMonotonic(id); ok {
		urlRank = page.URLRank
	}
	d := rankedDocument{id: id, urlRank: urlRank, score: score, present: present}
	if present {
		if s.sortRoot.Type == 0 {
			d.number, err = strconv.ParseFloat(value, 64)
			if err != nil {
				return s.inconsistent("invalid numeric sort value")
			}
		} else {
			d.text = value
		}
	}
	// Heap entries own string keys only when they are retained.
	if len(s.selected) < s.limit || s.limit > 0 && s.better(d, s.selected[0]) {
		d.text = strings.Clone(d.text)
		s.selected = keepCandidateBy(s.selected, d, s.limit, s.better)
	}
	s.c.peakCandidates = max(s.c.peakCandidates, len(s.selected))
	return nil
}
func (s *selectionCursor) sorted(ctx context.Context) (*Need, error) {
	for {
		if err := s.c.guard(ctx); err != nil {
			return nil, err
		}
		if s.sortLeaf != nil {
			for s.sortRow < len(s.sortLeaf.Rows) {
				if err := s.c.guard(ctx); err != nil {
					return nil, err
				}
				row := s.sortLeaf.Rows[s.sortRow]
				s.sortRow++
				s.sortID += row.DocDelta
				for s.candidate < len(s.ids) && s.ids[s.candidate] < s.sortID {
					if err := s.keep(ctx, s.ids[s.candidate], "", false); err != nil {
						return nil, err
					}
					s.candidate++
				}
				if s.candidate < len(s.ids) && s.ids[s.candidate] == s.sortID {
					if err := s.keep(ctx, s.sortID, row.Value, true); err != nil {
						return nil, err
					}
					s.candidate++
				}
			}
			s.sortLeaf = nil
			s.sortRow = 0
			s.sortID = 0
		}
		if s.route == nil {
			break
		}
		step, err := s.route.Next(ctx)
		if err != nil {
			return nil, err
		}
		if step.Need != nil {
			return step.Need, nil
		}
		if step.Done {
			s.route = nil
			break
		}
		s.sortLeaf = step.Leaf.(*format.SortLeaf)
	}
	for s.candidate < len(s.ids) {
		if err := s.keep(ctx, s.ids[s.candidate], "", false); err != nil {
			return nil, err
		}
		s.candidate++
	}
	slices.SortFunc(s.selected, func(a, b rankedDocument) int {
		if s.better(a, b) {
			return -1
		}
		if s.better(b, a) {
			return 1
		}
		return 0
	})
	s.phase = 3
	return nil, nil
}
func (s *selectionCursor) Next(ctx context.Context) (QueryStep, error) {
	for s.phase < 3 {
		if err := s.c.guard(ctx); err != nil {
			return QueryStep{}, err
		}
		if s.phase == 0 {
			if s.key < len(s.keys) && s.c.profile.Name != "" {
				if s.route == nil {
					if err := s.filterRoute(ctx, &s.keys[s.key]); err != nil {
						return QueryStep{}, err
					}
				}
				need, done, err := s.scan(ctx)
				if err != nil {
					return QueryStep{}, err
				}
				if need != nil {
					return QueryStep{Need: need}, nil
				}
				if done {
					s.key++
				}
				continue
			}
			if err := s.apply(ctx); err != nil {
				return QueryStep{}, err
			}
			s.phase = 1
		}
		if s.phase == 1 {
			if (s.c.request.Facets || s.c.valuesOnly) && s.c.profile.Name != "" {
				if s.route == nil {
					if err := s.filterRoute(ctx, nil); err != nil {
						return QueryStep{}, err
					}
				}
				need, _, err := s.scan(ctx)
				if err != nil {
					return QueryStep{}, err
				}
				if need != nil {
					return QueryStep{Need: need}, nil
				}
			}
			s.phase = 2
			n := len(s.ids)
			s.limit = n
			if p := s.c.request.Page; p != nil {
				s.limit = min(n, min(n, p.Offset)+min(p.Limit, n-min(n, p.Offset)))
			}
			s.selected = make([]rankedDocument, 0, s.limit)
			if opt := s.c.request.Sort; opt != nil {
				for i := range s.c.profile.Sorts {
					root := &s.c.profile.Sorts[i]
					if root.Field == opt.Field {
						s.sortRoot = root
						break
					}
				}
			}
			if s.sortRoot != nil && len(s.ids) > 0 {
				r, err := newRoute(ctx, s.c.q, tree.Collection{Role: format.RoleSorts, SortType: s.sortRoot.Type, Context: format.Context{Profile: s.c.profile.Name, Field: s.sortRoot.Field}}, s.sortRoot.Root, routeSpan{IDs: s.ids})
				if err != nil {
					return QueryStep{}, err
				}
				s.route = r
			}
		}
		if s.phase == 2 {
			need, err := s.sorted(ctx)
			if err != nil {
				return QueryStep{}, err
			}
			if need != nil {
				return QueryStep{Need: need}, nil
			}
		}
	}
	return QueryStep{Done: true}, nil
}
func (s *selectionCursor) Supply(ctx context.Context, n Need, raw []byte, err error) error {
	if s.member != nil {
		return s.member.Supply(ctx, n, raw, err)
	}
	if s.route != nil {
		return s.route.Supply(ctx, n, raw, err)
	}
	return s.inconsistent("selection has no outstanding dependency")
}
