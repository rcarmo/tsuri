package search

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rcarmo/tsuri/analysis"
)

// PrefixMode controls automatic prefix expansion for unquoted plain words.
type PrefixMode string

const (
	// PrefixExplicit matches prefixes only on plain words ending in '*' (TSURI-009.2).
	PrefixExplicit PrefixMode = ""
	// PrefixLast treats the trailing unquoted plain word (>= 2 runes, not followed by
	// whitespace or a quote) as a prefix word for search-as-you-type inputs.
	PrefixLast PrefixMode = "last"
	// PrefixAuto combines PrefixLast with an automatic prefix fallback when an earlier or
	// space-terminated unquoted plain word (>= 2 runes) has zero exact stem matches.
	PrefixAuto PrefixMode = "auto"
	// PrefixAll treats every unquoted plain word (>= 2 runes) as a prefix word.
	PrefixAll PrefixMode = "all"
)

func parseQuery(text, profile string) []matchClause {
	return parseQueryMode(text, profile, PrefixExplicit)
}

func isCJKWord(w analysis.QueryWord) bool {
	if w.Text == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(w.Text)
	return analysis.IsCJKRune(r)
}

func parseQueryMode(text, profile string, mode PrefixMode) []matchClause {
	if mode == "explicit" {
		mode = PrefixExplicit
	}
	var clauses []matchClause
	var phrase []analysis.QueryWord
	var token strings.Builder
	quoted := false
	lastUnquotedIdx := -1
	endedWithDelimiter := true

	flush := func() {
		raw := token.String()
		token.Reset()
		if raw == "" {
			return
		}
		if quoted {
			phrase = append(phrase, analysis.AnalyseQuery(strings.ReplaceAll(raw, "*", ""), profile)...)
			lastUnquotedIdx = -1
			return
		}
		explicitPrefix := strings.HasSuffix(raw, "*")
		analysed := analysis.AnalyseQuery(strings.TrimRight(raw, "*"), profile)
		for i := 0; i < len(analysed); {
			w := analysed[i]
			// Group contiguous CJK characters within one unspaced run into an adjacent phrase!
			if isCJKWord(w) {
				j := i + 1
				for j < len(analysed) && isCJKWord(analysed[j]) {
					j++
				}
				if j-i > 1 {
					clauses = append(clauses, matchClause{words: append([]analysis.QueryWord(nil), analysed[i:j]...)})
					lastUnquotedIdx = -1
					i = j
					continue
				}
			}
			clause := matchClause{words: []analysis.QueryWord{w}}
			isFinalInRun := i == len(analysed)-1
			if len(w.Terms) > 0 {
				folded := analysis.Fold(w.Terms[0].Surface)
				switch {
				case explicitPrefix && isFinalInRun:
					clause.prefix = folded
				case !isCJKWord(w) && utf8.RuneCountInString(folded) >= 2:
					if mode == PrefixAll {
						clause.prefix = folded
					} else if mode == PrefixAuto {
						clause.fallbackPrefix = folded
					}
				}
			}
			clauses = append(clauses, clause)
			if !(explicitPrefix && isFinalInRun) && !isCJKWord(w) {
				lastUnquotedIdx = len(clauses) - 1
			} else {
				lastUnquotedIdx = -1
			}
			i++
		}
	}
	endPhrase := func() {
		if len(phrase) > 0 {
			clauses = append(clauses, matchClause{words: phrase})
			lastUnquotedIdx = -1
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
			endedWithDelimiter = true
		case unicode.Is(unicode.White_Space, r) || analysis.IsCJKDelimiter(r):
			flush()
			if !quoted {
				endedWithDelimiter = true
			}
		default:
			token.WriteRune(r)
			if !quoted {
				endedWithDelimiter = false
			}
		}
	}
	flush()
	if quoted {
		endPhrase()
	}
	if (mode == PrefixLast || mode == PrefixAuto) && !endedWithDelimiter && lastUnquotedIdx >= 0 {
		cl := &clauses[lastUnquotedIdx]
		if cl.prefix == "" && len(cl.words) == 1 && len(cl.words[0].Terms) > 0 {
			folded := analysis.Fold(cl.words[0].Terms[0].Surface)
			if utf8.RuneCountInString(folded) >= 2 {
				cl.prefix = folded
				cl.fallbackPrefix = ""
			}
		}
	}
	return clauses
}
