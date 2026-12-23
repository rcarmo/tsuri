package analysis

import (
	"strings"
	"unicode"

	"github.com/rcarmo/tsuri/internal/grapheme"
	"golang.org/x/text/unicode/norm"
	"unicode/utf8"
)

// AnalyserVersion identifies the term analysis rules. Indexes built with a
// different version are incompatible.
const AnalyserVersion = "tsuri-analysis-v1"

// Term kinds.
const (
	KindWord     = "word"
	KindCompound = "compound"
	KindEmoji    = "emoji"
)

// Term is one searchable occurrence. Key is the retrieval key derived from
// Surface, the lower-cased spelling, under the profile. A Variant term carries
// the key of the surface's accent-free spelling and follows its primary term.
// Several terms can share a display-token position.
type Term struct {
	Key      string `json:"key"`
	Surface  string `json:"surface"`
	Position uint32 `json:"position"`
	Weight   uint8  `json:"weight"`
	Origin   string `json:"origin"`
	Kind     string `json:"kind"`
	Variant  bool   `json:"variant,omitempty"`
}

// Analysis is the analysed form of one document.
type Analysis struct {
	Version   string `json:"version"`
	Profile   string `json:"profile"`
	WordCount uint32 `json:"word_count"`
	Terms     []Term `json:"terms"`
}

// AnalyseDocument derives terms from an extraction using the profile selected
// by its language. Terms are ordered by position, then as produced for each
// token: word, compound parts, emoji.
func AnalyseDocument(e Extraction) Analysis {
	p := ProfileFor(e.Language)
	out := Analysis{Version: AnalyserVersion, Profile: p.Name, WordCount: uint32(len(e.Tokens)), Terms: make([]Term, 0, len(e.Tokens))}
	var scratch [4]indexable
	var previous [64]wordResult
	for _, tok := range e.Tokens {
		slot := &previous[wordSlot(tok.Text, tok.Weight)]
		if slot.valid && slot.text == tok.Text && slot.weight == tok.Weight {
			// Read by index: append may move the output backing array.
			for i := slot.start; i < slot.end; i++ {
				term := out.Terms[i]
				term.Position = tok.Position
				term.Origin = tok.Origin
				out.Terms = append(out.Terms, term)
			}
			continue
		}
		start := len(out.Terms)
		for _, w := range analyseWordInto(scratch[:0], tok.Text, p, tok.Weight) {
			out.Terms = append(out.Terms, Term{
				Key: w.key, Surface: w.surface, Position: tok.Position,
				Weight: w.weight, Origin: tok.Origin, Kind: w.kind, Variant: w.variant,
			})
		}
		*slot = wordResult{text: tok.Text, weight: tok.Weight, start: start, end: len(out.Terms), valid: true}
	}
	return out
}

// Cache only references into this document's already-owned output. Fixed size
// bounds scratch for unique vocabularies; collisions merely cause recomputation.
type wordResult struct {
	text       string
	start, end int
	weight     uint8
	valid      bool
}

func wordSlot(text string, weight uint8) uint32 {
	hash := uint32(2166136261)
	for i := 0; i < len(text); i++ {
		hash = (hash ^ uint32(text[i])) * 16777619
	}
	return (hash ^ uint32(weight)) & 63
}

// QueryWord is one space-delimited query word and its terms.
type QueryWord struct {
	Text  string `json:"text"`
	Terms []Term `json:"terms"`
}

// AnalyseQuery splits a query on white space and analyses each word with
// the same rules as AnalyseDocument. Query terms have weight 0, no origin
// and the position of their word. Words that yield no term are dropped.
func splitQueryTokens(query string) []string {
	var tokens []string
	for i := 0; i < len(query); {
		r, w := utf8.DecodeRuneInString(query[i:])
		if unicode.IsSpace(r) || IsCJKDelimiter(r) {
			i += w
			continue
		}
		if IsCJKRune(r) {
			end := i + w
			for end < len(query) {
				nr, nw := utf8.DecodeRuneInString(query[end:])
				if !unicode.IsMark(nr) {
					break
				}
				end += nw
			}
			tokens = append(tokens, query[i:end])
			i = end
			continue
		}
		end := i + w
		for end < len(query) {
			nr, nw := utf8.DecodeRuneInString(query[end:])
			if unicode.IsSpace(nr) || IsCJKDelimiter(nr) || IsCJKRune(nr) {
				break
			}
			end += nw
		}
		tokens = append(tokens, query[i:end])
		i = end
	}
	return tokens
}

func AnalyseQuery(query, language string) []QueryWord {
	p := ProfileFor(language)
	out := []QueryWord{}
	for _, raw := range splitQueryTokens(query) {
		words := analyseWord(raw, p, 0)
		if len(words) == 0 {
			continue
		}
		qw := QueryWord{Text: raw}
		for _, w := range words {
			qw.Terms = append(qw.Terms, Term{Key: w.key, Surface: w.surface, Position: uint32(len(out)), Kind: w.kind, Variant: w.variant})
		}
		out = append(out, qw)
	}
	return out
}

type indexable struct {
	key, surface, kind string
	weight             uint8
	variant            bool
}

// appendKeys appends the primary term for surface and, if the profile gives
// one, its variant.
func appendKeys(out []indexable, p Profile, surface, kind string, weight uint8) []indexable {
	key, variant, ok := p.Keys(surface)
	if key == "" {
		return out // folds to nothing, such as a lone combining mark
	}
	out = append(out, indexable{key: key, surface: surface, kind: kind, weight: weight})
	if ok && variant != "" {
		out = append(out, indexable{key: variant, surface: surface, kind: kind, weight: weight, variant: true})
	}
	return out
}

// analyseWord returns the terms for one display token.
func analyseWord(raw string, p Profile, weight uint8) []indexable {
	return analyseWordInto(nil, raw, p, weight)
}

func analyseWordInto(out []indexable, raw string, p Profile, weight uint8) []indexable {
	raw = norm.NFC.String(raw)
	plain := plainASCIIWord(raw)
	surface := lowerTermRunes(raw)
	if surface != "" {
		out = appendKeys(out, p, surface, KindWord, weight)
	}
	// Lower-case ASCII letters/digits have neither compound boundaries nor
	// emoji. Keep the general Unicode rules for every other token.
	if plain {
		return out
	}
	if parts := compoundParts(raw); len(parts) > 1 || (len(parts) == 1 && parts[0] != surface) {
		var kept []string
		for _, part := range parts {
			if len([]rune(part)) > 1 {
				kept = append(kept, part)
			}
		}
		partWeight := uint8(0)
		if weight > 0 && len(kept) > 0 {
			partWeight = max(weight/uint8(min(len(kept), 255)), 1)
		}
		for _, part := range kept {
			out = appendKeys(out, p, part, KindCompound, partWeight)
		}
	}
	for _, e := range emoji(raw) {
		out = append(out, indexable{key: e, surface: e, kind: KindEmoji, weight: weight})
	}
	return out
}

func plainASCIIWord(s string) bool {
	if s == "" {
		return false
	}
	for i := range s {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// lowerTermRunes keeps letters, numbers and marks, with simple lower-case
// mapping per rune.
func lowerTermRunes(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isWordRune(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// fold removes nonspacing marks after canonical decomposition, maps Greek
// final sigma to sigma, then recomposes the result.
func fold(s string) string {
	ascii := true
	for i := range s {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	d := norm.NFD.String(s)
	var b strings.Builder
	for _, r := range d {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == 'ς':
			b.WriteRune('σ')
		default:
			b.WriteRune(r)
		}
	}
	return norm.NFC.String(b.String())
}

// compoundParts splits a token at runs of non-word runes and at case
// boundaries: lower to upper ("camelCase") and the last upper of an upper
// run followed by lower ("HTTPServer"). Parts are lower-cased.
func compoundParts(s string) []string {
	var parts []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, lowerTermRunes(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		if !isWordRune(r) {
			flush()
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) {
			prev := cur[len(cur)-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return parts
}

// emoji returns grapheme clusters that start with an Other_Symbol rune or a
// regional indicator, in order and with duplicates kept.
func emoji(s string) []string {
	var out []string
	state := -1
	for len(s) > 0 {
		var cluster string
		cluster, s, state = grapheme.FirstInString(s, state)
		r, _ := utf8.DecodeRuneInString(cluster)
		if r != utf8.RuneError && (unicode.Is(unicode.So, r) || (r >= 0x1F1E6 && r <= 0x1F1FF)) {
			out = append(out, cluster)
		}
	}
	return out
}
