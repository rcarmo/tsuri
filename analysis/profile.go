package analysis

import (
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/stem/english"
	"gitea.local/rcarmo/tsuri/internal/stem/portuguese"
	"gitea.local/rcarmo/tsuri/internal/stem/snowball"
)

// Profile names. ProfileUnknown disables stemming.
const (
	ProfileUnknown    = "unknown"
	ProfileEnglish    = "en"
	ProfilePortuguese = "pt"
)

// Profile is a language analysis profile.
type Profile struct {
	Name string
	stem func(*snowball.Env) bool
	// stemFirst stems the prepared surface and folds the stem, and adds a
	// variant key for the folded surface. Otherwise the surface is folded
	// and then stemmed, giving one key.
	stemFirst bool
	prepare   func(string) string
}

// ProfileFor selects a profile from a BCP 47 language tag by its primary
// subtag. Unsupported and empty tags select ProfileUnknown.
func ProfileFor(language string) Profile {
	primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(language)), "-")
	switch primary {
	case "en":
		return Profile{Name: ProfileEnglish, stem: english.Stem}
	case "pt":
		return Profile{Name: ProfilePortuguese, stem: portuguese.Stem, stemFirst: true, prepare: preparePortuguese}
	}
	return Profile{Name: ProfileUnknown}
}

// Stem applies the profile's Snowball stemmer. ProfileUnknown returns word.
func (p Profile) Stem(word string) string {
	if p.stem == nil {
		return word
	}
	env := snowball.NewEnv(word)
	p.stem(env)
	return env.Current()
}

// Keys returns the retrieval key of a lower-cased surface and, for
// stem-first profiles, the key of its folded spelling when that differs.
func (p Profile) Keys(surface string) (key, variant string, ok bool) {
	if !p.stemFirst {
		return p.Stem(fold(surface)), "", false
	}
	key = p.stemPrepared(surface)
	if folded := fold(surface); folded != surface {
		if variant = p.stemPrepared(folded); variant != key {
			return key, variant, true
		}
	}
	return key, "", false
}

func (p Profile) stemPrepared(s string) string {
	if p.prepare != nil {
		s = p.prepare(s)
	}
	return fold(p.Stem(s))
}

// Portuguese endings written without accents, restored in words of at
// least three letters, then the plural endings that map to -ão. First match
// wins in each list.
var (
	ptRestore = [][2]string{{"coes", "ções"}, {"cao", "ção"}, {"oes", "ões"}, {"aes", "ães"}, {"ao", "ão"}}
	ptPlural  = [][2]string{{"ões", "ão"}, {"ães", "ão"}, {"ãos", "ão"}}
)

func preparePortuguese(w string) string {
	if utf8.RuneCountInString(w) >= 3 {
		for _, r := range ptRestore {
			if strings.HasSuffix(w, r[0]) {
				w = strings.TrimSuffix(w, r[0]) + r[1]
				break
			}
		}
	}
	for _, r := range ptPlural {
		if strings.HasSuffix(w, r[0]) && len(w) > len(r[0]) {
			w = strings.TrimSuffix(w, r[0]) + r[1]
			break
		}
	}
	return w
}

// Fold applies TSURI-003.4 folding.
func Fold(s string) string { return fold(s) }
