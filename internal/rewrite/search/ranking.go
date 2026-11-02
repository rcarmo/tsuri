package search

import (
	"context"
	"math"
	"sort"
)

const K1, B, BodyWeight = 1.2, 0.75, 24.0

type rankedDocument struct {
	id    uint32
	score float64
}

func betterDocument(a, b rankedDocument) bool {
	return a.score > b.score || a.score == b.score && a.id < b.id
}

// keepCandidate keeps the worst selected document at the root without boxing
// each candidate through heap.Interface.
func keepCandidate(h []rankedDocument, d rankedDocument, limit int) []rankedDocument {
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
	for _, unit := range units {
		if len(unit.docs[id]) == 0 {
			return false
		}
	}
	return true
}
func (c *QueryCursor) rank(ctx context.Context) (Response, error) {
	q := c.q
	fail := func(message string) (Response, error) {
		return Response{}, failure(q.e.head.Manifest.Path, CodeInconsistent, message)
	}
	if len(c.matches) == 0 || len(c.fields) == 0 {
		return Response{}, nil
	}
	// Full field/unit DF is checked before the conjunctive intersection.
	for _, clause := range c.matches {
		for field, units := range clause {
			for _, unit := range units {
				if err := q.guard(ctx); err != nil {
					return Response{}, err
				}
				state := c.fields[field]
				if len(unit.docs) > 0 && (uint64(len(unit.docs)) > uint64(state.field.Documents) || state.field.TotalWords == 0) {
					return fail("matched unit exceeds field statistics")
				}
			}
		}
	}
	var ids []uint32
	for _, units := range c.matches[0] {
		if len(units) > 0 {
			for id := range units[0].docs {
				if completeField(units, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	n := 0
	for _, id := range ids {
		if err := q.guard(ctx); err != nil {
			return Response{}, err
		}
		if n > 0 && ids[n-1] == id {
			continue
		}
		complete := true
		for _, clause := range c.matches {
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
	response := Response{Total: n}
	limit := n
	if page := c.request.Page; page != nil {
		limit = min(n, min(n, page.Offset)+min(page.Limit, n-min(n, page.Offset)))
	}
	selected := make([]rankedDocument, 0, limit)
	for _, id := range ids {
		if err := q.guard(ctx); err != nil {
			return Response{}, err
		}
		score := 0.0
		for _, clause := range c.matches {
			for field, units := range clause {
				if !completeField(units, id) {
					continue
				}
				state := c.fields[field]
				words, ok := state.words[id]
				if !ok || words == 0 {
					return fail("matching document has no field length")
				}
				avg := float64(state.field.TotalWords) / float64(state.field.Documents)
				for _, unit := range units {
					if err := q.guard(ctx); err != nil {
						return Response{}, err
					}
					tf := 0.0
					for _, hit := range unit.docs[id] {
						tf += hit.value / BodyWeight
					}
					df := float64(len(unit.docs))
					idf := math.Log1p((float64(state.field.Documents) - df + 0.5) / (df + 0.5))
					normaliser := K1 * (1 - B + B*float64(words)/avg)
					score += idf * tf * (K1 + 1) / (tf + normaliser)
				}
			}
		}
		if math.IsNaN(score) || math.IsInf(score, 0) || score < 0 {
			return fail("invalid query score")
		}
		selected = keepCandidate(selected, rankedDocument{id: id, score: score}, limit)
		c.peakCandidates = max(c.peakCandidates, len(selected))
	}
	sort.Slice(selected, func(i, j int) bool { return betterDocument(selected[i], selected[j]) })
	if page := c.request.Page; page != nil {
		offset := min(len(selected), page.Offset)
		selected = selected[offset:]
	}
	order := make([]int, len(c.fields))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return c.fields[order[i]].field.Name < c.fields[order[j]].field.Name })
	if len(selected) > 0 {
		response.Results = make([]Result, len(selected))
	}
	for i, doc := range selected {
		if err := q.guard(ctx); err != nil {
			return Response{}, err
		}
		result, positions, err := materialiseTextResult(ctx, q, c.profile.Name, c.fields, c.matches, order, doc)
		if err != nil {
			return Response{}, err
		}
		c.materialisedPositions += positions
		response.Results[i] = result
	}
	return response, nil
}
func materialiseTextResult(ctx context.Context, q *objectRequest, profile string, fields []queryField, clauses []queryClause, order []int, doc rankedDocument) (Result, int, error) {
	result := Result{DocID: doc.id, Score: doc.score, profile: profile, generation: q.generation}
	total := 0
	for _, field := range order {
		if err := q.guard(ctx); err != nil {
			return Result{}, 0, err
		}
		count := 0
		for _, clause := range clauses {
			if completeField(clause[field], doc.id) {
				for _, unit := range clause[field] {
					count += len(unit.docs[doc.id])
				}
			}
		}
		if count == 0 {
			continue
		}
		hits := make([]occurrence, 0, count)
		for _, clause := range clauses {
			if completeField(clause[field], doc.id) {
				for _, unit := range clause[field] {
					hits = append(hits, unit.docs[doc.id]...)
				}
			}
		}
		sort.Slice(hits, func(i, j int) bool {
			if hits[i].position != hits[j].position {
				return hits[i].position < hits[j].position
			}
			return hits[i].value > hits[j].value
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
		location := FieldLocation{Field: fields[field].field.Name, WordCount: fields[field].words[doc.id], Positions: make([]uint32, n), Weights: make([]float64, n)}
		for i, hit := range hits[:n] {
			location.Positions[i] = hit.position
			location.Weights[i] = hit.value
		}
		total += n
		result.Locations = append(result.Locations, location)
		if location.Field == "body" {
			result.Positions = ownedSlice(location.Positions)
			result.Weights = ownedSlice(location.Weights)
		}
	}
	// Locations are public too; discard append slack before returning them.
	result.Locations = ownedSlice(result.Locations)
	return result, total, nil
}
