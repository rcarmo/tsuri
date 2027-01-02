package search

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/rcarmo/tsuri/format"
)

const K1, B, BodyWeight = 1.2, 0.75, 24.0

type rankedDocument struct {
	id           uint32
	urlRank      uint32
	profileOrder int
	score        float64
	present      bool
	text         string
	number       float64
}

func betterTieBreak(a, b rankedDocument) bool {
	if a.profileOrder != b.profileOrder {
		return a.profileOrder < b.profileOrder
	}
	if a.urlRank != b.urlRank {
		return a.urlRank < b.urlRank
	}
	return a.id < b.id
}

func betterDocument(a, b rankedDocument) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	return betterTieBreak(a, b)
}

func keepCandidate(h []rankedDocument, d rankedDocument, limit int) []rankedDocument {
	return keepCandidateBy(h, d, limit, betterDocument)
}
func keepCandidateBy(h []rankedDocument, d rankedDocument, limit int, betterDocument func(rankedDocument, rankedDocument) bool) []rankedDocument {
	if limit == 0 {
		return h
	}
	if len(h) < limit {
		h = append(h, d)
		for child := len(h) - 1; child > 0; {
			parent := (child - 1) / 2
			if !betterDocument(h[parent], h[child]) {
				break
			}
			h[parent], h[child] = h[child], h[parent]
			child = parent
		}
		return h
	}
	if !betterDocument(d, h[0]) {
		return h
	}
	h[0] = d
	for parent := 0; parent < len(h)/2; {
		child := parent*2 + 1
		if child+1 < len(h) && betterDocument(h[child], h[child+1]) {
			child++
		}
		if !betterDocument(h[parent], h[child]) {
			break
		}
		h[parent], h[child] = h[child], h[parent]
		parent = child
	}
	return h
}

func completeField(units []matchUnit, id uint32) bool {
	if len(units) == 0 {
		return false
	}
	for i := range units {
		if !units[i].hasDoc(id) {
			return false
		}
	}
	return true
}

func (c *QueryCursor) matchingIDs(ctx context.Context) ([]uint32, error) {
	q := c.q
	fail := func(message string) ([]uint32, error) {
		return nil, failure(q.e.head.Manifest.Path, CodeInconsistent, message)
	}
	if len(c.matches) == 0 || len(c.fields) == 0 {
		return nil, nil
	}
	totalUnits := 0
	for _, clause := range c.matches {
		for field, units := range clause {
			for i := range units {
				totalUnits++
				if err := q.guard(ctx); err != nil {
					return nil, err
				}
				state := c.fields[field]
				dc := units[i].docCount()
				if dc > 0 && (uint64(dc) > uint64(state.field.Documents) || state.field.TotalWords == 0) {
					return fail("matched unit exceeds field statistics")
				}
			}
		}
	}
	c.scoreCursors = make([]int, totalUnits)
	c.pageCursor = 0

	// Pick the clause whose cross-field union upper bound is smallest to seed k-way intersection!
	seedClause := 0
	bestBound := int(^uint(0) >> 1)
	for ci, clause := range c.matches {
		bound := 0
		for _, units := range clause {
			if len(units) > 0 {
				bound += units[0].docCount()
			}
		}
		if bound < bestBound {
			bestBound = bound
			seedClause = ci
		}
	}
	if bestBound == 0 {
		return nil, nil
	}

	ids := make([]uint32, 0, bestBound)
	for _, units := range c.matches[seedClause] {
		if len(units) == 0 {
			continue
		}
		n0 := units[0].docCount()
		if len(units) == 1 {
			for k := 0; k < n0; k++ {
				ids = append(ids, units[0].docAt(k))
			}
			continue
		}
		subCursors := make([]int, len(units))
		for k := 0; k < n0; k++ {
			id := units[0].docAt(k)
			ok := true
			for u := 1; u < len(units); u++ {
				if _, found := units[u].weightSumAt(id, &subCursors[u]); !found {
					ok = false
					break
				}
			}
			if ok {
				ids = append(ids, id)
			}
		}
	}
	if len(c.matches[seedClause]) > 1 {
		slices.Sort(ids)
	}
	n := 0
	for _, id := range ids {
		if err := q.guard(ctx); err != nil {
			return nil, err
		}
		if n > 0 && ids[n-1] == id {
			continue
		}
		complete := true
		for ci, clause := range c.matches {
			if ci == seedClause {
				continue
			}
			found := false
			for _, units := range clause {
				if completeField(units, id) {
					found = true
					break
				}
			}
			if !found {
				complete = false
				break
			}
		}
		if complete {
			ids[n] = id
			n++
		}
	}
	ids = ids[:n]
	if uint64(n) > uint64(c.profile.Documents) {
		return fail("query matches exceed profile document count")
	}
	return ids, nil
}

func (c *QueryCursor) lookupPageMonotonic(id uint32) (format.Page, bool) {
	pages := c.pages
	p := c.pageCursor
	if p >= len(pages) || pages[p].DocDelta > id {
		return format.PageInExpanded(pages, id)
	}
	if len(pages)-p > 16 && pages[min(p+8, len(pages)-1)].DocDelta < id {
		idx, ok := slices.BinarySearchFunc(pages[p:], id, func(row format.Page, target uint32) int {
			if row.DocDelta < target {
				return -1
			}
			if row.DocDelta > target {
				return 1
			}
			return 0
		})
		c.pageCursor = p + idx
		if !ok {
			return format.Page{}, false
		}
		return pages[p+idx], true
	}
	for p < len(pages) && pages[p].DocDelta < id {
		p++
	}
	c.pageCursor = p
	if p < len(pages) && pages[p].DocDelta == id {
		return pages[p], true
	}
	return format.Page{}, false
}

func (c *QueryCursor) score(ctx context.Context, id uint32) (float64, error) {
	q := c.q
	if err := q.guard(ctx); err != nil {
		return 0, err
	}
	page, havePage := c.lookupPageMonotonic(id)
	score := 0.0
	cursorBase := 0
	for _, clause := range c.matches {
		for field, units := range clause {
			if len(units) == 0 {
				continue
			}
			unitCount := len(units)
			if len(c.scoreCursors) < cursorBase+unitCount {
				c.scoreCursors = make([]int, cursorBase+unitCount)
			}
			// Check all units of this field using monotonic cursors!
			matched := true
			var unitSums [4]float64
			var heapSums []float64
			sums := unitSums[:0]
			if unitCount > len(unitSums) {
				heapSums = make([]float64, 0, unitCount)
				sums = heapSums
			}
			for u := 0; u < unitCount; u++ {
				wsum, ok := units[u].weightSumAt(id, &c.scoreCursors[cursorBase+u])
				if !ok {
					matched = false
					break
				}
				sums = append(sums, wsum)
			}
			cursorBase += unitCount
			if !matched {
				continue
			}
			state := c.fields[field]
			if !havePage || int(state.index) >= len(page.Words) || page.Words[state.index] == 0 {
				return 0, failure(q.e.head.Manifest.Path, CodeInconsistent, "matching document has no field length")
			}
			words := page.Words[state.index]
			avg := float64(state.field.TotalWords) / float64(state.field.Documents)
			normaliser := K1 * (1 - B + B*float64(words)/avg)
			for u := 0; u < unitCount; u++ {
				if err := q.guard(ctx); err != nil {
					return 0, err
				}
				tf := sums[u] / BodyWeight
				df := float64(units[u].docCount())
				idf := math.Log1p((float64(state.field.Documents) - df + 0.5) / (df + 0.5))
				score += idf * tf * (K1 + 1) / (tf + normaliser)
			}
		}
	}
	if math.IsNaN(score) || math.IsInf(score, 0) || score < 0 {
		return 0, failure(q.e.head.Manifest.Path, CodeInconsistent, "invalid query score")
	}
	return score, nil
}

func (c *QueryCursor) materialise(ctx context.Context, ids []uint32, selected []rankedDocument, facets map[string]map[string]int) (Response, error) {
	q := c.q
	response := Response{Total: len(ids), Facets: facets}
	if page := c.request.Page; page != nil {
		offset := min(len(selected), page.Offset)
		selected = selected[offset:]
	}
	order := make([]int, len(c.fields))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(c.fields[a].field.Name, c.fields[b].field.Name) })
	if len(selected) > 0 {
		response.Results = make([]Result, len(selected))
	}
	var locations, positions, scratch int
	for _, doc := range selected {
		if err := q.guard(ctx); err != nil {
			return Response{}, err
		}
		for _, field := range order {
			count := resultFieldSize(c.matches, field, doc.id)
			if count == 0 {
				continue
			}
			locations++
			positions += count
			if c.fields[field].field.Name == "body" {
				positions += count
			}
			scratch = max(scratch, count)
		}
	}
	storage := newTextResultStorage(locations, positions, scratch)
	for i, doc := range selected {
		if err := q.guard(ctx); err != nil {
			return Response{}, err
		}
		result, positions, err := materialiseTextResult(ctx, q, c.profile.Name, c.fields, c.pages, c.matches, order, doc, &storage)
		if err != nil {
			return Response{}, err
		}
		c.materialisedPositions += positions
		response.Results[i] = result
	}
	return response, nil
}

const (
	resultSlabPositions = 4096
	resultSlabLocations = 1024
)

type textResultStorage struct {
	remLocations int
	remPositions int
	locations    []FieldLocation
	positions    []uint32
	weights      []float64
	hits         []occurrence
}

func newTextResultStorage(locations, positions, scratch int) textResultStorage {
	locInit := min(locations, resultSlabLocations)
	posInit := min(positions, resultSlabPositions)
	var locBuf []FieldLocation
	if locInit > 0 {
		locBuf = make([]FieldLocation, locInit)
	}
	var posBuf []uint32
	var wgtBuf []float64
	if posInit > 0 {
		posBuf = make([]uint32, posInit)
		wgtBuf = make([]float64, posInit)
	}
	return textResultStorage{
		remLocations: locations - locInit,
		remPositions: positions - posInit,
		locations:    locBuf,
		positions:    posBuf,
		weights:      wgtBuf,
		hits:         make([]occurrence, 0, scratch),
	}
}

func (s *textResultStorage) takeLocations(n int) []FieldLocation {
	if n == 0 {
		return nil
	}
	if len(s.locations) < n {
		chunk := min(max(s.remLocations, n), max(n, resultSlabLocations))
		s.locations = make([]FieldLocation, chunk)
		s.remLocations = max(0, s.remLocations-chunk)
	}
	out := s.locations[:n:n]
	s.locations = s.locations[n:]
	return out
}

func (s *textResultStorage) take(n int) ([]uint32, []float64) {
	if len(s.positions) < n {
		chunk := min(max(s.remPositions, n), max(n, resultSlabPositions))
		s.positions = make([]uint32, chunk)
		s.weights = make([]float64, chunk)
		s.remPositions = max(0, s.remPositions-chunk)
	}
	p, w := s.positions[:n:n], s.weights[:n:n]
	s.positions, s.weights = s.positions[n:], s.weights[n:]
	return p, w
}
func resultFieldSize(clauses []queryClause, field int, id uint32) int {
	count := 0
	for _, clause := range clauses {
		if completeField(clause[field], id) {
			for i := range clause[field] {
				count += len(clause[field][i].docHits(id))
			}
		}
	}
	return count
}
func materialiseTextResult(ctx context.Context, q *objectRequest, profile string, fields []queryField, pages []format.Page, clauses []queryClause, order []int, doc rankedDocument, storage *textResultStorage) (Result, int, error) {
	page, _ := format.PageInExpanded(pages, doc.id)
	result := Result{DocID: doc.id, Score: doc.score, profile: profile, generation: q.generation}
	fieldCount := 0
	for _, field := range order {
		if resultFieldSize(clauses, field, doc.id) > 0 {
			fieldCount++
		}
	}
	locs := storage.takeLocations(fieldCount)
	locIdx := 0
	total := 0
	for _, field := range order {
		if err := q.guard(ctx); err != nil {
			return Result{}, 0, err
		}
		count := resultFieldSize(clauses, field, doc.id)
		if count == 0 {
			continue
		}
		hits := storage.hits[:0]
		for _, clause := range clauses {
			if completeField(clause[field], doc.id) {
				for i := range clause[field] {
					hits = append(hits, clause[field][i].docHits(doc.id)...)
				}
			}
		}
		slices.SortFunc(hits, func(a, b occurrence) int {
			if a.position < b.position {
				return -1
			}
			if a.position > b.position {
				return 1
			}
			if a.value > b.value {
				return -1
			}
			if a.value < b.value {
				return 1
			}
			return 0
		})
		n := 0
		for _, hit := range hits {
			if err := q.guard(ctx); err != nil {
				return Result{}, 0, err
			}
			if n > 0 && hits[n-1].position == hit.position {
				continue
			}
			hits[n] = hit
			n++
		}
		p, w := storage.take(n)
		var wordCount uint32
		if int(fields[field].index) < len(page.Words) {
			wordCount = page.Words[fields[field].index]
		}
		location := FieldLocation{Field: fields[field].field.Name, WordCount: wordCount, Positions: p, Weights: w}
		for i, hit := range hits[:n] {
			location.Positions[i] = hit.position
			location.Weights[i] = hit.value
		}
		locs[locIdx] = location
		locIdx++
		if location.Field == "body" {
			result.Positions, result.Weights = storage.take(n)
			copy(result.Positions, location.Positions)
			copy(result.Weights, location.Weights)
		}
		total += n
	}
	if locs != nil {
		result.Locations = locs[:locIdx:locIdx]
	}
	return result, total, nil
}
