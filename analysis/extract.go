// Package analysis defines versioned document analysis with explicit surface
// occurrences and display text.
package analysis

import (
	"bytes"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// ExtractionProfile identifies the HTML extraction rules used by ExtractHTML.
const ExtractionProfile = "tsuri-extraction-v0"

// MaxHTMLBytes is the largest document ExtractHTML accepts.
const MaxHTMLBytes = 8 << 20

// ErrDocumentTooLarge reports input larger than MaxHTMLBytes.
var ErrDocumentTooLarge = errors.New("analysis: HTML document exceeds size limit")

const (
	// weightUnit is the stored weight of normal body text.
	weightUnit = 24
	// maxWeightMultiplier bounds explicit weights to 10 × weightUnit.
	maxWeightMultiplier = 10

	originBody      = "body"
	originHeading   = "heading"
	originAttribute = "attribute"
)

// Extraction is the searchable record produced from one HTML document.
type Extraction struct {
	SourceKey   string       `json:"source_key"`
	Profile     string       `json:"profile"`
	Language    string       `json:"language"`
	DisplayText string       `json:"display_text"`
	Anchors     []Anchor     `json:"anchors"`
	Occurrences []Occurrence `json:"occurrences"`
}

// Anchor identifies an element with an id by display-token positions.
// EndPosition is exclusive.
type Anchor struct {
	ID            string `json:"id"`
	Element       string `json:"element"`
	Text          string `json:"text"`
	StartPosition uint32 `json:"start_position"`
	EndPosition   uint32 `json:"end_position"`
}

// Occurrence is one searchable term at a display-token position.
type Occurrence struct {
	Term     string `json:"term"`
	Position uint32 `json:"position"`
	Weight   uint8  `json:"weight"`
	Origin   string `json:"origin"`
}

// ExtractHTML extracts searchable text from a complete HTML document under
// ExtractionProfile. It performs no I/O.
func ExtractHTML(sourceKey string, document []byte) (Extraction, error) {
	if len(document) > MaxHTMLBytes {
		return Extraction{}, ErrDocumentTooLarge
	}
	doc, err := html.Parse(bytes.NewReader(document))
	if err != nil {
		return Extraction{}, err
	}
	out := Extraction{SourceKey: sourceKey, Profile: ExtractionProfile, Language: "unknown"}
	if root := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Html }); root != nil {
		if lang := strings.ToLower(strings.TrimSpace(attr(root, "lang"))); lang != "" {
			out.Language = lang
		}
	}

	var t text
	for _, root := range contentRoots(doc) {
		t.walk(root, style{weight: weightUnit, origin: originBody})
		t.boundary()
	}
	t.finish(&out)
	return out, nil
}

// style is the extraction context applied to each rune.
type style struct {
	weight   uint8
	explicit bool
	origin   string
}

// anchorRef records an element with an id and the display runes it encloses.
type anchorRef struct {
	id, element string
	start, end  int
}

// text accumulates runes with their style. Whitespace collapses as it is added.
type text struct {
	runes   []rune
	styles  []style
	anchors []anchorRef
	space   bool
}

func (t *text) add(s string, st style) {
	for _, r := range s {
		if unicode.IsSpace(r) {
			t.space = true
			continue
		}
		if t.space && len(t.runes) > 0 {
			t.runes = append(t.runes, ' ')
			t.styles = append(t.styles, style{})
		}
		t.space = false
		t.runes = append(t.runes, r)
		t.styles = append(t.styles, st)
	}
}

func (t *text) boundary() { t.space = true }

func (t *text) walk(n *html.Node, st style) {
	switch n.Type {
	case html.TextNode:
		t.add(n.Data, st)
		return
	case html.ElementNode:
		if excluded(n) {
			return
		}
		// Indexed attribute values belong to the enclosing context and
		// precede the element's own content.
		if names, ok := dataAttr(n, "index-attrs"); ok {
			at := st
			at.origin = originAttribute
			for _, name := range strings.Split(names, ",") {
				t.boundary()
				t.add(attr(n, strings.TrimSpace(name)), at)
				t.boundary()
			}
		}
		if id := strings.Join(strings.Fields(attr(n, "id")), ""); id != "" {
			i := len(t.anchors)
			t.anchors = append(t.anchors, anchorRef{id: id, element: n.Data, start: len(t.runes)})
			defer func() { t.anchors[i].end = len(t.runes) }()
		}
		if raw, ok := dataAttr(n, "weight"); ok {
			st.weight, st.explicit = explicitWeight(raw), true
		}
		if level := headingLevel(n.DataAtom); level > 0 {
			st.origin = originHeading
			if !st.explicit {
				st.weight = uint8((8 - level) * weightUnit)
			}
		}
		if n.DataAtom == atom.Img || isBlock(n.DataAtom) {
			t.boundary()
			defer t.boundary()
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		t.walk(c, st)
	}
}

// explicitWeight converts a data weight attribute. Values are multiples of
// normal body weight, clamped to [0, maxWeightMultiplier]. A positive weight
// never rounds to zero; an unparseable weight is normal body weight.
func explicitWeight(raw string) uint8 {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 32)
	if err != nil || math.IsNaN(v) {
		return weightUnit
	}
	if v <= 0 {
		return 0
	}
	w := uint8(math.Min(v, maxWeightMultiplier) * weightUnit)
	return max(w, 1)
}

func (t *text) finish(out *Extraction) {
	out.DisplayText = string(t.runes)
	out.Anchors = []Anchor{}
	out.Occurrences = []Occurrence{}

	var termStarts []int
	for i := 0; i < len(t.runes); {
		if !isTermRune(t.runes[i]) {
			i++
			continue
		}
		j := i
		for j < len(t.runes) && isTermRune(t.runes[j]) {
			j++
		}
		st := t.styles[i]
		out.Occurrences = append(out.Occurrences, Occurrence{
			Term:     strings.ToLower(string(t.runes[i:j])),
			Position: uint32(len(termStarts)),
			Weight:   st.weight,
			Origin:   st.origin,
		})
		termStarts = append(termStarts, i)
		i = j
	}
	for _, ref := range t.anchors {
		out.Anchors = append(out.Anchors, Anchor{
			ID:            ref.id,
			Element:       ref.element,
			Text:          strings.TrimSpace(string(t.runes[ref.start:ref.end])),
			StartPosition: uint32(sort.SearchInts(termStarts, ref.start)),
			EndPosition:   uint32(sort.SearchInts(termStarts, ref.end)),
		})
	}
}

func isTermRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r)
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return true
		}
	}
	return false
}

func find(n *html.Node, match func(*html.Node) bool) *html.Node {
	if n.Type == html.ElementNode && match(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := find(c, match); found != nil {
			return found
		}
	}
	return nil
}

func isBodyRoot(n *html.Node) bool {
	return n.Type == html.ElementNode && (hasAttr(n, "data-tsuri-body") || hasAttr(n, "data-pagefind-body"))
}

// contentRoots returns the outermost marked body elements in document order,
// or the <body> element when no element is marked.
func contentRoots(doc *html.Node) []*html.Node {
	var roots []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if isBodyRoot(n) {
			roots = append(roots, n)
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(roots) > 0 {
		return roots
	}
	if body := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Body }); body != nil {
		return []*html.Node{body}
	}
	return nil
}

// dataAttr reads data-tsuri-<name>, falling back to data-pagefind-<name>.
func dataAttr(n *html.Node, name string) (string, bool) {
	for _, prefix := range []string{"data-tsuri-", "data-pagefind-"} {
		if hasAttr(n, prefix+name) {
			return attr(n, prefix+name), true
		}
	}
	return "", false
}

// excluded reports elements whose text and attributes are not indexed.
// Every ignore value, including unrecognised values, excludes text.
func excluded(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Head, atom.Style, atom.Script, atom.Noscript, atom.Label, atom.Form,
		atom.Svg, atom.Footer, atom.Nav, atom.Iframe, atom.Template:
		return true
	}
	if n.Namespace == "svg" && n.Data == "svg" {
		return true
	}
	_, ignored := dataAttr(n, "ignore")
	return ignored
}

// headingLevel returns 1 to 6 for h1 to h6, and 0 otherwise.
func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	}
	return 0
}

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.Address, atom.Article, atom.Aside, atom.Blockquote, atom.Br, atom.Dd, atom.Div,
		atom.Dl, atom.Dt, atom.Fieldset, atom.Figcaption, atom.Figure, atom.Footer, atom.Form,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Header, atom.Hr, atom.Li,
		atom.Main, atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Section, atom.Table, atom.Td,
		atom.Th, atom.Tr, atom.Ul:
		return true
	}
	return false
}
