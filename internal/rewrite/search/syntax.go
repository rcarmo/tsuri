package search

import (
	"strings"
	"unicode"

	"gitea.local/rcarmo/tsuri/analysis"
)

func parseQuery(text, profile string) []matchClause {
	var clauses []matchClause
	var phrase []analysis.QueryWord
	var token strings.Builder
	quoted := false
	flush := func() {
		raw := token.String()
		token.Reset()
		if raw == "" {
			return
		}
		if quoted {
			phrase = append(phrase, analysis.AnalyseQuery(strings.ReplaceAll(raw, "*", ""), profile)...)
			return
		}
		prefix := strings.HasSuffix(raw, "*")
		for _, w := range analysis.AnalyseQuery(strings.TrimRight(raw, "*"), profile) {
			clause := matchClause{words: []analysis.QueryWord{w}}
			if prefix && len(w.Terms) > 0 {
				clause.prefix = analysis.Fold(w.Terms[0].Surface)
			}
			clauses = append(clauses, clause)
		}
	}
	endPhrase := func() {
		if len(phrase) > 0 {
			clauses = append(clauses, matchClause{words: phrase})
		}
		phrase = nil
	}
	for _, r := range text {
		switch {
		case r == '"':
			flush()
			if quoted {
				endPhrase()
			}
			quoted = !quoted
		case unicode.Is(unicode.White_Space, r):
			flush()
		default:
			token.WriteRune(r)
		}
	}
	flush()
	if quoted {
		endPhrase()
	}
	return clauses
}
