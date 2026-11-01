package refcorpus

import (
	"strings"
	"sync"
)

// Language describes one corpus language.
type Language struct {
	Code  string // HTML lang value and analysis profile
	Words int    // vocabulary size
}

var functionWords = map[string][]string{
	"en": strings.Fields(`the of and to a in is that it for was on are as with be by this
		at from or have an not but which they you his all were can one there their has
		been more if will would so what about when up out into than other some them its
		only then also these could like new any after most over just how first because`),
	"pt": strings.Fields(`de a o que e do da em um para é com não uma os no se na por mais
		as dos como mas foi ao ele das tem à seu sua ou ser quando muito há nos já está
		eu também só pelo pela até isso ela entre era depois sem mesmo aos ter seus quem
		nas me esse eles estão você tinha foram essa num nem suas meu às minha têm numa`),
}

type syllables struct {
	onsets, nuclei, accented, codas, suffixes []string
}

var syllableTables = map[string]syllables{
	"en": {
		onsets:   strings.Fields("b c d f g h j k l m n p r s t v w y z bl br ch cl cr dr fl fr gr pl pr sh sl sp st th tr"),
		nuclei:   strings.Fields("a e i o u a e i o u ea ee oo ai ou ie"),
		codas:    append([]string{"", "", ""}, strings.Fields("n r s t l m nd st ng ck rt")...),
		suffixes: append([]string{"", "", "", "", ""}, strings.Fields("s s ed ing er ers ly tion tions ness able ment")...),
	},
	"pt": {
		onsets:   strings.Fields("b c d f g j l m n p r s t v br cr dr fr gr pr tr ch lh nh qu"),
		nuclei:   strings.Fields("a e i o u a e o a o ei ou ai"),
		accented: strings.Fields("á é í ó ú â ê ô ã õ"),
		codas:    append([]string{"", "", "", ""}, strings.Fields("s r l m n")...),
		suffixes: append([]string{"", "", "", ""}, strings.Fields("s s ção ções ão ões mente ado ada ados ar er ir inho inha eiro eira")...),
	},
}

// vocabulary holds the words of one language by Zipf rank, with the
// cumulative table used to draw them.
type vocabulary struct {
	words []string
	zipf  []uint64
}

var (
	vocabMu    sync.Mutex
	vocabCache = map[Language]*vocabulary{}
)

// vocab returns the vocabulary for a language. Words depend only on the
// language code and size.
func vocab(l Language) *vocabulary {
	vocabMu.Lock()
	defer vocabMu.Unlock()
	if v, ok := vocabCache[l]; ok {
		return v
	}
	fw := functionWords[l.Code]
	tab := syllableTables[l.Code]
	words := make([]string, 0, l.Words)
	seen := make(map[string]bool, l.Words)
	for _, w := range fw {
		if len(words) == l.Words {
			break
		}
		if !seen[w] {
			seen[w] = true
			words = append(words, w)
		}
	}
	r := newRNG(purposeVocab, langID(l.Code))
	for len(words) < l.Words {
		w := tab.word(r, len(words))
		if seen[w] {
			continue
		}
		seen[w] = true
		words = append(words, w)
	}
	v := &vocabulary{words: words, zipf: zipfTable(len(words))}
	vocabCache[l] = v
	return v
}

// word builds one generated word. Frequent ranks are shorter.
func (t syllables) word(r *rng, rank int) string {
	n := 1 + r.intn(2)
	switch {
	case rank >= 20000:
		n = 2 + r.intn(3)
	case rank >= 2000:
		n = 2 + r.intn(2)
	}
	accent := -1
	if len(t.accented) > 0 && r.chance(3, 10) {
		accent = r.intn(n)
	}
	var b strings.Builder
	for i := range n {
		if i > 0 || r.chance(4, 5) {
			b.WriteString(t.onsets[r.intn(len(t.onsets))])
		}
		if i == accent {
			b.WriteString(t.accented[r.intn(len(t.accented))])
		} else {
			b.WriteString(t.nuclei[r.intn(len(t.nuclei))])
		}
		if i == n-1 || r.chance(1, 4) {
			b.WriteString(t.codas[r.intn(len(t.codas))])
		}
	}
	b.WriteString(t.suffixes[r.intn(len(t.suffixes))])
	return b.String()
}

func (v *vocabulary) draw(r *rng) string { return v.words[r.weighted(v.zipf)] }

// drawFrom draws from ranks at or above min, for content words such as
// titles and headings.
func (v *vocabulary) drawFrom(r *rng, min int) string {
	for {
		i := r.weighted(v.zipf)
		if i >= min {
			return v.words[i]
		}
	}
}

func langID(code string) uint64 {
	var h uint64 = 1469598103934665603
	for i := 0; i < len(code); i++ {
		h = (h ^ uint64(code[i])) * 1099511628211
	}
	return h
}
