package search

import (
	"gitea.local/rcarmo/tsuri/format"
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
type fieldRankWork struct {
	score     float64
	clauses   int
	positions map[string]positionHits
	words     map[string]uint32
}

func rankFieldClauses(clauses [][]fieldClauseMatch) map[uint32]fieldScored {
	out := map[uint32]fieldScored{}
	for id, work := range rankFieldWork(clauses) {
		out[id] = fieldScored{Score: work.score, Locations: work.locations()}
	}
	return out
}

func rankFieldWork(clauses [][]fieldClauseMatch) map[uint32]*fieldRankWork {
	docs := map[uint32]*fieldRankWork{}
	for clause, fields := range clauses {
		seen := map[uint32]bool{}
		for _, field := range fields {
			scores := rank(field.Units, format.LanguageRoot{Documents: field.Field.Documents, TotalWords: field.Field.TotalWords}, field.Words)
			for id, score := range scores {
				d := docs[id]
				if d == nil {
					if clause != 0 {
						continue
					}
					d = &fieldRankWork{positions: map[string]positionHits{}, words: map[string]uint32{}}
					docs[id] = d
				}
				if d.clauses != clause && !seen[id] {
					continue
				}
				d.score += score.score
				for _, hit := range score.positions {
					p := d.positions[field.Field.Name]
					p = p.insert(hit.position, hit.counted(), true)
					d.positions[field.Field.Name] = p
				}
				d.words[field.Field.Name] = field.Words[id]
				seen[id] = true
			}
		}
		for id, d := range docs {
			if !seen[id] {
				delete(docs, id)
			} else {
				d.clauses++
			}
		}
	}
	return docs
}

func (d *fieldRankWork) locations() []FieldLocation {
	fields := make([]string, 0, len(d.positions))
	for field := range d.positions {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	locations := make([]FieldLocation, 0, len(fields))
	for _, field := range fields {
		positions := d.positions[field]
		loc := FieldLocation{Field: field, WordCount: d.words[field], Positions: make([]uint32, len(positions)), Weights: make([]float64, len(positions))}
		for i, p := range positions {
			loc.Positions[i], loc.Weights[i] = p.position, p.value
		}
		locations = append(locations, loc)
	}
	return locations
}

func (d *fieldRankWork) materialise(r *Result) {
	r.Locations = d.locations()
	if positions := d.positions["body"]; len(positions) != 0 {
		r.Positions = make([]uint32, len(positions))
		r.Weights = make([]float64, len(positions))
		for i, p := range positions {
			r.Positions[i], r.Weights[i] = p.position, p.value
		}
	}
}
