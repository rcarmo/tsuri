package analysis

import (
	"strings"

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
}

// ProfileFor selects a profile from a BCP 47 language tag by its primary
// subtag. Unsupported and empty tags select ProfileUnknown.
func ProfileFor(language string) Profile {
	primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(language)), "-")
	switch primary {
	case "en":
		return Profile{Name: ProfileEnglish, stem: english.Stem}
	case "pt":
		return Profile{Name: ProfilePortuguese, stem: portuguese.Stem}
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
