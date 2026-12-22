package refcorpus

import (
	"fmt"
	"html"
	"strconv"
	"strings"
)

// Profile fixes the corpus shape. Pages selects a prefix of the same corpus.
type Profile struct {
	Name           string     `json:"name"`
	Pages          int        `json:"pages"`
	Seed           uint64     `json:"seed"`
	EnglishPercent int        `json:"english_percent"`
	Languages      []Language `json:"languages"`
	LengthScale    string     `json:"length_scale,omitempty"`
}

// R10k is the representative production profile (~2,000 source words/page).
func R10k() Profile {
	return Profile{
		Name:           "r10k",
		Pages:          10000,
		Seed:           1,
		EnglishPercent: 70,
		Languages:      []Language{{"en", 60000}, {"pt", 50000}},
		LengthScale:    "2k",
	}
}

// R5k is the intermediate 5,000-page prefix of R10k.
func R5k() Profile { p := R10k(); p.Name, p.Pages = "r5k", 5000; return p }

// R1k is the 1,000-page profiling prefix of R10k.
func R1k() Profile { p := R10k(); p.Name, p.Pages = "r1k", 1000; return p }

// R20k is the 20,000-page capped stress extension of R10k.
func R20k() Profile { p := R10k(); p.Name, p.Pages = "r20k", 20000; return p }

// Legacy800 retains the earlier ~801-word synthetic distribution for comparative digest tests.
func Legacy800() Profile {
	return Profile{
		Name:           "r65k",
		Pages:          65536,
		Seed:           1,
		EnglishPercent: 70,
		Languages:      []Language{{"en", 60000}, {"pt", 50000}},
	}
}

// R65k is an alias for Legacy800 kept only for historical tooling fixtures.
func R65k() Profile { return Legacy800() }

// ProfileByName resolves a named benchmark profile.
func ProfileByName(name string) (Profile, error) {
	switch name {
	case "r1k":
		return R1k(), nil
	case "r5k":
		return R5k(), nil
	case "r10k", "":
		return R10k(), nil
	case "r20k":
		return R20k(), nil
	case "legacy800", "r65k":
		return Legacy800(), nil
	default:
		return Profile{}, fmt.Errorf("refcorpus: unknown profile %q", name)
	}
}

// Rev selects independently reproducible content revisions.
type Rev struct{ Body, Meta, Tag, Typo, Insert3 uint32 }

// Page contains one generated source document.
type Page struct {
	Index                int
	Key, URL, Lang, HTML string
	BodyTokens           int
}

// Generator owns validated corpus parameters and immutable vocabularies.
type Generator struct {
	profile Profile
	words   [2]*vocabulary
	bins    [][2]int
	weights []uint64
}

// New validates a profile before allocating vocabulary storage.
func New(p Profile) (*Generator, error) {
	if p.Pages < 0 || p.Pages > 1000000 || p.EnglishPercent < 0 || p.EnglishPercent > 100 || len(p.Languages) != 2 {
		return nil, fmt.Errorf("refcorpus: invalid profile")
	}
	for i, code := range []string{"en", "pt"} {
		if p.Languages[i].Code != code || p.Languages[i].Words < 101 || p.Languages[i].Words > 100000 {
			return nil, fmt.Errorf("refcorpus: invalid %s vocabulary", code)
		}
	}
	bins, weights := lengthBinsShort, lengthWeightsShort
	switch p.LengthScale {
	case "", "short":
	case "2k":
		bins, weights = lengthBins2k, lengthWeights2k
	default:
		return nil, fmt.Errorf("refcorpus: unknown length scale %q", p.LengthScale)
	}
	p.Languages = append([]Language(nil), p.Languages...)
	return &Generator{
		profile: p,
		words:   [2]*vocabulary{vocab(p.Languages[0]), vocab(p.Languages[1])},
		bins:    bins,
		weights: weights,
	}, nil
}

// Page generates one document without consulting other pages.
func (g *Generator) Page(index int, rev Rev) (Page, error) {
	if index < 0 || index >= 1000000 {
		return Page{}, fmt.Errorf("refcorpus: invalid page index %d", index)
	}
	r := newRNG(g.profile.Seed, purposeStruct, uint64(index))
	lang := 0
	if !r.chance(g.profile.EnglishPercent, 100) {
		lang = 1
	}
	v := g.words[lang]
	title := wordText(v, r, r.between(3, 9), true)
	length := g.bins[r.weighted(g.weights)]
	remaining := r.between(length[0], length[1])
	var sizes []int
	for remaining > 0 {
		n := remaining
		if remaining > 120 {
			n = r.between(30, 120)
			if remaining-n < 30 {
				n = remaining - 30
			}
		}
		sizes = append(sizes, n)
		remaining -= n
	}
	versions := make([]uint32, len(sizes))
	if rev.Body > 100000 {
		return Page{}, fmt.Errorf("refcorpus: body revision too large")
	}
	for k := uint32(1); k <= rev.Body; k++ {
		j := newRNG(g.profile.Seed, purposeEdit, uint64(index), uint64(k)).intn(len(sizes))
		versions[j]++
	}
	section := sections[r.weighted(sectionWeights)]
	year := 2002 + r.weighted(yearWeights)
	date := fmt.Sprintf("%04d%02d%02d", year, r.between(1, 12), r.between(1, 28))
	var b strings.Builder
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"%s\"><head><meta charset=\"utf-8\"><title>%s</title></head><body>\n<nav>navigation-marker</nav>\n<main data-tsuri-body><h1>%s</h1>\n", g.profile.Languages[lang].Code, html.EscapeString(title), html.EscapeString(title))
	tokens := len(strings.Fields(title))
	nextHeading := 0
	for j, n := range sizes {
		if j == nextHeading {
			h := newRNG(g.profile.Seed, purposeHeading, uint64(index), uint64(j))
			text := wordText(v, h, h.between(2, 6), true)
			tokens += len(strings.Fields(text))
			fmt.Fprintf(&b, "<h2 id=\"s%d\">%s</h2>\n", j, html.EscapeString(text))
			nextHeading = j + h.between(3, 6)
		}
		pr := newRNG(g.profile.Seed, purposePara, uint64(index), uint64(j), uint64(versions[j]))
		b.WriteString("<p>")
		if j == 0 && rev.Insert3 > 0 {
			ir := newRNG(g.profile.Seed, purposeEdit, uint64(index), uint64(rev.Insert3)+1_000_000)
			for ins := range 3 {
				if ins > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(html.EscapeString(v.drawFrom(ir, 500)))
			}
			b.WriteByte(' ')
			tokens += 3
		}
		for k := range n {
			if k > 0 {
				b.WriteByte(' ')
			}
			rawWord := v.draw(pr)
			if j == 0 && k == 0 && rev.Typo > 0 {
				rawWord = fmt.Sprintf("%sqzx%d", rawWord, rev.Typo)
			}
			w := html.EscapeString(rawWord)
			switch {
			case k%71 == 19:
				b.WriteString("<em>" + w + "</em>")
			case k%83 == 41:
				b.WriteString("<a href=\"/reference/\">" + w + "</a>")
			default:
				b.WriteString(w)
			}
		}
		b.WriteString("</p>\n")
		tokens += n
	}
	b.WriteString("</main>\n<div hidden>\n")
	mr := newRNG(g.profile.Seed, purposeMeta, uint64(index), uint64(rev.Meta))
	field := func(attr, name, value string) {
		fmt.Fprintf(&b, "<span data-tsuri-%s=\"%s:%s\"></span>\n", attr, name, html.EscapeString(value))
	}
	field("meta", "description", wordText(v, mr, mr.between(12, 30), false))
	field("meta", "summary", wordText(v, mr, mr.between(25, 60), false))
	field("filter", "section", section)
	field("filter", "year", strconv.Itoa(year))
	for _, tag := range g.tags(index, rev.Tag) {
		field("filter", "tag", tag)
	}
	field("sort", "date", date)
	field("sort", "title", title)
	b.WriteString("</div>\n<footer>footer-marker</footer>\n</body></html>\n")
	return Page{Index: index, Key: fmt.Sprintf("p/%06d/index.html", index), URL: fmt.Sprintf("/p/%06d/", index), Lang: g.profile.Languages[lang].Code, HTML: b.String(), BodyTokens: tokens}, nil
}

var lengthBinsShort = [][2]int{{50, 150}, {150, 300}, {300, 500}, {500, 800}, {800, 1200}, {1200, 2000}, {2000, 4000}, {4000, 8000}}
var lengthWeightsShort = cumulative([]uint64{7, 15, 22, 24, 16, 11, 4, 1})

// lengthBins2k and lengthWeights2k average ~1,925 paragraph tokens plus ~75
// title/heading tokens (~2,000 source words/page) with right-skewed dispersion.
var lengthBins2k = [][2]int{{120, 360}, {360, 750}, {750, 1350}, {1350, 2150}, {2150, 3250}, {3250, 5000}, {5000, 8000}, {8000, 14000}}
var lengthWeights2k = cumulative([]uint64{8, 15, 23, 23, 16, 10, 4, 1})

var sections = strings.Fields("notes links reviews hardware software networking linux windows apple android development photography music games books life")
var sectionWeights = zipfTable(len(sections))
var tagWeights = zipfTable(400)
var yearWeights = func() []uint64 {
	w := make([]uint64, 25)
	for i := range w {
		w[i] = uint64(i + 1)
	}
	return cumulative(w)
}()

func wordText(v *vocabulary, r *rng, n int, content bool) string {
	words := make([]string, n)
	for i := range words {
		if content {
			words[i] = v.drawFrom(r, 100)
		} else {
			words[i] = v.draw(r)
		}
	}
	return strings.Join(words, " ")
}

func (g *Generator) tags(index int, revision uint32) []string {
	r := newRNG(g.profile.Seed, purposeTag, uint64(index), 0)
	first := newRNG(g.profile.Seed, purposeTag, uint64(index)).weighted(tagWeights)
	ids := []int{first}
	n := r.between(1, 5)
	for len(ids) < n {
		id := r.weighted(tagWeights)
		found := false
		for _, prev := range ids {
			if prev == id {
				found = true
				break
			}
		}
		if !found {
			ids = append(ids, id)
		}
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fmt.Sprintf("topic-%03d", (id+int(revision%400))%400)
	}
	return out
}
