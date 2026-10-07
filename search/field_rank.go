package search

import (
	"math"
	"sort"
)

// FieldLocation is a compact field-local match, without URL or display text.
type FieldLocation struct {
	Field     string    `json:"field"`
	WordCount uint32    `json:"wordCount"`
	Positions []uint32  `json:"positions"`
	Weights   []float64 `json:"weights"`
}
type fieldScored struct {
	Score     float64
	Locations []FieldLocation
}
type fieldRankSlot struct {
	name      string
	words     uint32
	positions positionHits
}

type fieldRankWork struct {
	score   float64
	clauses int
	fields  []fieldRankSlot
}

func fieldRankCandidates(work map[uint32]*fieldRankWork) map[uint32]*scored {
	out := make(map[uint32]*scored, len(work))
	storage := make([]scored, len(work))
	i := 0
	for id, d := range work {
		storage[i] = scored{score: d.score, bodyWords: d.body().words, fieldWork: d}
		out[id] = &storage[i]
		i++
	}
	return out
}

func (d *fieldRankWork) body() fieldRankSlot {
	for _, field := range d.fields {
		if field.name == "body" {
			return field
		}
	}
	return fieldRankSlot{}
}

func rankFieldClauses(clauses [][]fieldClauseMatch) map[uint32]fieldScored {
	out := map[uint32]fieldScored{}
	for id, work := range rankFieldWork(clauses) {
		out[id] = fieldScored{Score: work.score, Locations: work.locations()}
	}
	return out
}

func rankFieldWork(clauses [][]fieldClauseMatch) map[uint32]*fieldRankWork {
	capacity := 0
	if len(clauses) > 0 {
		for _, field := range clauses[0] {
			for _, unit := range field.Units {
				capacity = max(capacity, len(unit))
			}
		}
	}
	docs := make(map[uint32]*fieldRankWork, capacity)
	fieldIndex := map[string]int{}
	var names []string
	for _, fields := range clauses {
		for _, field := range fields {
			if _, exists := fieldIndex[field.Field.Name]; !exists {
				fieldIndex[field.Field.Name] = 0
				names = append(names, field.Field.Name)
			}
		}
	}
	sort.Strings(names)
	if len(clauses) == 0 {
		return docs
	}
	for _, field := range clauses[0] {
		for _, unit := range field.Units {
			for id := range unit {
				docs[id] = nil
			}
		}
	}
	if len(clauses) > 1 {
		for id := range docs {
			for _, fields := range clauses {
				matched := false
				for _, field := range fields {
					if len(field.Units) == 0 {
						continue
					}
					complete := true
					for _, unit := range field.Units {
						if _, ok := unit[id]; !ok {
							complete = false
							break
						}
					}
					if complete {
						matched = true
						break
					}
				}
				if !matched {
					delete(docs, id)
					break
				}
			}
		}
	}
	work := make([]fieldRankWork, len(docs))
	slots := make([]fieldRankSlot, len(docs)*len(names))
	i := 0
	for id := range docs {
		work[i].fields = slots[i*len(names) : (i+1)*len(names) : (i+1)*len(names)]
		docs[id] = &work[i]
		i++
	}
	for i, name := range names {
		fieldIndex[name] = i
	}
	for clause, fields := range clauses {
		for _, field := range fields {
			if len(field.Units) == 1 {
				unit := field.Units[0]
				n := float64(len(unit))
				idf := math.Log(1 + (float64(field.Field.Documents)-n+0.5)/(n+0.5))
				avg := float64(field.Field.TotalWords) / float64(field.Field.Documents)
				for id, positions := range unit {
					if d := docs[id]; d != nil {
						var tf float64
						for _, occurrence := range positions {
							tf += occurrence.counted().value / BodyWeight
						}
						norm := K1 * (1 - B + B*float64(field.Words[id])/avg)
						d.addField(clause, fieldIndex[field.Field.Name], field.Field.Name, field.Words[id], idf*tf*(K1+1)/(tf+norm), positions)
					}
				}
				continue
			}
			if len(field.Units) == 0 {
				continue
			}
			candidates := field.Units[0]
			for _, unit := range field.Units[1:] {
				if len(unit) < len(candidates) {
					candidates = unit
				}
			}
			capacity := func(id uint32) int {
				if docs[id] == nil {
					return 0
				}
				n := 0
				for _, unit := range field.Units {
					positions, ok := unit[id]
					if !ok {
						return 0
					}
					n += len(positions)
				}
				return n
			}
			total := 0
			for id := range candidates {
				total += capacity(id)
			}
			storage := make(positionHits, total)
			idfs := make([]float64, len(field.Units))
			for i, unit := range field.Units {
				n := float64(len(unit))
				idfs[i] = math.Log(1 + (float64(field.Field.Documents)-n+0.5)/(n+0.5))
			}
			avg := float64(field.Field.TotalWords) / float64(field.Field.Documents)
			offset := 0
			for id := range candidates {
				n := capacity(id)
				if n == 0 {
					continue
				}
				positions := storage[offset : offset : offset+n]
				offset += n
				var score float64
				for i, unit := range field.Units {
					var tf float64
					for _, occurrence := range unit[id] {
						h := occurrence.counted()
						tf += h.value / BodyWeight
						positions = positions.insert(occurrence.position, h, true)
					}
					norm := K1 * (1 - B + B*float64(field.Words[id])/avg)
					score += idfs[i] * tf * (K1 + 1) / (tf + norm)
				}
				docs[id].addField(clause, fieldIndex[field.Field.Name], field.Field.Name, field.Words[id], score, positions)
			}
		}
		for id, d := range docs {
			if d.clauses != clause+1 {
				delete(docs, id)
			}
		}
	}
	return docs
}

func (d *fieldRankWork) addField(clause, index int, name string, words uint32, score float64, positions positionHits) {
	if d.clauses == clause {
		d.clauses++
	} else if d.clauses != clause+1 {
		return
	}
	d.score += score
	slot := &d.fields[index]
	p := slot.positions
	if len(p) == 0 {
		slot.positions = positions
	} else {
		// A previous clause may borrow matcher scratch; merge into a private copy.
		p = append(positionHits(nil), p...)
		for _, hit := range positions {
			p = p.insert(hit.position, hit.counted(), true)
		}
		slot.positions = p
	}
	slot.name, slot.words = name, words
}

func (d *fieldRankWork) locations() []FieldLocation {
	n := 0
	for _, field := range d.fields {
		if len(field.positions) != 0 {
			n++
		}
	}
	locations := make([]FieldLocation, 0, n)
	for _, field := range d.fields {
		positions := field.positions
		if len(positions) == 0 {
			continue
		}
		loc := FieldLocation{Field: field.name, WordCount: field.words, Positions: make([]uint32, len(positions)), Weights: make([]float64, len(positions))}
		for i, p := range positions {
			loc.Positions[i], loc.Weights[i] = p.position, p.value
		}
		locations = append(locations, loc)
	}
	return locations
}

func (d *fieldRankWork) materialise(r *Result) {
	r.Locations = d.locations()
	if positions := d.body().positions; len(positions) != 0 {
		r.Positions = make([]uint32, len(positions))
		r.Weights = make([]float64, len(positions))
		for i, p := range positions {
			r.Positions[i], r.Weights[i] = p.position, p.value
		}
	}
}
