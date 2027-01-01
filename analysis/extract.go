package analysis

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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

// Extraction is the display text and weighted display tokens of one HTML
// document. AnalyseDocument derives searchable terms from it.
type Extraction struct {
	SourceKey   string   `json:"source_key"`
	Profile     string   `json:"profile"`
	Language    string   `json:"language"`
	DisplayText string   `json:"display_text"`
	Tokens      []Token  `json:"tokens"`
	Anchors     []Anchor `json:"anchors"`
	// Fields holds metadata, filters and sorts (TSURI-002.12, TSURI-009.16).
	Fields *Fields `json:"fields,omitempty"`
}

// Fields are a document's metadata, filters and sort values.
type Fields struct {
	Meta    map[string]string    `json:"meta,omitempty"`
	Filters map[string][]string  `json:"filters,omitempty"`
	Sorts   map[string]SortValue `json:"sorts,omitempty"`
}

// SortValue is a typed sort value (TSURI-009.17).
type SortValue struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Sort value types.
const (
	SortNumber = "number"
	SortString = "string"
)

// Token is one display token: a space-delimited run of DisplayText that
// contains at least one letter, number, mark or other symbol. Start and End
// are UTF-8 byte offsets into DisplayText; End is exclusive.
type Token struct {
	Text     string `json:"text"`
	Start    uint32 `json:"start"`
	End      uint32 `json:"end"`
	Position uint32 `json:"position"`
	Weight   uint8  `json:"weight"`
	Origin   string `json:"origin"`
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

// ExtractHTML extracts searchable text from a complete HTML document under
// ExtractionProfile. It performs no I/O.
func ExtractHTML(sourceKey string, document []byte) (Extraction, error) {
	out, _, err := ExtractHTMLWithTitle(sourceKey, document)
	return out, err
}

// ExtractHTMLWithTitle also returns the first non-empty HTML title before the
// body. The title uses collapsed whitespace and is not part of the display text.
func ExtractHTMLWithTitle(sourceKey string, document []byte) (Extraction, string, error) {
	if len(document) > MaxHTMLBytes {
		return Extraction{}, "", ErrDocumentTooLarge
	}
	doc, err := html.Parse(bytes.NewReader(document))
	if err != nil {
		return Extraction{}, "", err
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
	out.Fields = extractFields(doc)
	return out, documentTitle(doc), nil
}

func documentTitle(doc *html.Node) string {
	var title string
	find(doc, func(n *html.Node) bool {
		if n.Namespace != "" {
			return false
		}
		switch n.DataAtom {
		case atom.Body:
			return true
		case atom.Title:
			var b strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					b.WriteString(c.Data)
				}
			}
			title = strings.Join(strings.Fields(b.String()), " ")
			return title != ""
		}
		return false
	})
	return title
}

func isNumberText(s string) bool {
	i := 0
	if len(s) > 0 && s[0] == '-' {
		i++
	}
	digits := func() bool {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i > start
	}
	if !digits() {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		if !digits() {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if !digits() {
			return false
		}
	}
	return i == len(s)
}

// extractFields reads metadata, filter and sort attributes on every element
// in document order (TSURI-002.12–002.15). It returns nil when there are none.
func extractFields(doc *html.Node) *Fields {
	f := Fields{Meta: map[string]string{}, Filters: map[string][]string{}, Sorts: map[string]SortValue{}}
	seen := map[string]map[string]bool{}
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if name, value, ok := fieldAttr(n, "meta"); ok {
				if _, dup := f.Meta[name]; !dup {
					f.Meta[name] = value
				}
			}
			if name, value, ok := fieldAttr(n, "filter"); ok {
				if seen[name] == nil {
					seen[name] = map[string]bool{}
				}
				if !seen[name][value] {
					seen[name][value] = true
					f.Filters[name] = append(f.Filters[name], value)
				}
			}
			if name, value, ok := fieldAttr(n, "sort"); ok {
				if _, dup := f.Sorts[name]; !dup {
					f.Sorts[name] = sortValue(value)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(doc)
	for _, values := range f.Filters {
		sort.Strings(values)
	}
	if len(f.Meta) == 0 && len(f.Filters) == 0 && len(f.Sorts) == 0 {
		return nil
	}
	if len(f.Meta) == 0 {
		f.Meta = nil
	}
	if len(f.Filters) == 0 {
		f.Filters = nil
	}
	if len(f.Sorts) == 0 {
		f.Sorts = nil
	}
	return &f
}

// fieldAttr parses a name or name:value field attribute. Without a colon the
// value is the element's text.
func fieldAttr(n *html.Node, kind string) (name, value string, ok bool) {
	raw, ok := dataAttr(n, kind)
	if !ok {
		return "", "", false
	}
	name, value, colon := strings.Cut(raw, ":")
	if !colon {
		value = elementText(n)
	}
	name, value = trimSpace(name), trimSpace(value)
	if !validField(name) || !validField(value) {
		return "", "", false
	}
	return name, value, true
}

func trimSpace(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

func validField(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// elementText is an element's descendant text under the display-text white
// space and boundary rules, skipping the always-excluded elements but not
// ignored ones. An always-excluded element has no text.
func elementText(n *html.Node) string {
	if alwaysExcluded(n) {
		return ""
	}
	var t text
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			t.add(n.Data, style{})
			return
		case html.ElementNode:
			if alwaysExcluded(n) {
				return
			}
			if n.DataAtom == atom.Img || isBlock(n.DataAtom) {
				t.boundary()
				defer t.boundary()
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c)
	}
	return string(t.runes)
}

// sortValue types a sort value: canonical number text when it is a finite
// decimal number, otherwise a string (TSURI-002.14).
func sortValue(s string) SortValue {
	if isNumberText(s) {
		if v, err := strconv.ParseFloat(s, 64); err == nil && !math.IsInf(v, 0) {
			value := strconv.FormatFloat(v, 'g', -1, 64)
			if v == 0 {
				value = "0"
			}
			return SortValue{Type: SortNumber, Value: value}
		}
	}
	return SortValue{Type: SortString, Value: s}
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

// runeStyle stores only the weight and origin needed by finished tokens.
type runeStyle uint16

func packStyle(st style) runeStyle {
	var origin runeStyle
	switch st.origin {
	case originBody:
		origin = 1
	case originHeading:
		origin = 2
	case originAttribute:
		origin = 3
	}
	return runeStyle(st.weight) | origin<<8
}

func (s runeStyle) unpack() (uint8, string) {
	var origin string
	switch s >> 8 {
	case 1:
		origin = originBody
	case 2:
		origin = originHeading
	case 3:
		origin = originAttribute
	}
	return uint8(s), origin
}

// text accumulates runes with their style. Whitespace collapses as it is added.
type text struct {
	runes       []rune
	styles      []runeStyle
	anchors     []anchorRef
	seenAnchors map[string]bool
	space       bool
}

func (t *text) add(s string, st style) {
	// Count the normalised addition before growing, including a pending boundary.
	// Whitespace/invisible-only input must not reserve a document-sized buffer.
	n, space, have := 0, t.space, len(t.runes) > 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if invisible(r) {
			continue
		}
		if space && have {
			n++
		}
		n++
		space = false
		have = true
	}
	t.runes = slices.Grow(t.runes, n)
	t.styles = slices.Grow(t.styles, n)
	packed := packStyle(st)
	for _, r := range s {
		if unicode.IsSpace(r) {
			t.space = true
			continue
		}
		if invisible(r) {
			continue
		}
		if t.space && len(t.runes) > 0 {
			t.runes = append(t.runes, ' ')
			t.styles = append(t.styles, 0)
		}
		t.space = false
		t.runes = append(t.runes, r)
		t.styles = append(t.styles, packed)
	}
}

func (t *text) boundary() { t.space = true }

// invisible reports zero-width space, word joiner and byte order mark. They
// are removed from display text without splitting tokens. ZWJ and ZWNJ are
// kept because emoji sequences and some scripts depend on them.
func invisible(r rune) bool {
	return r == 0x200B || r == 0x2060 || r == 0xFEFF
}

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
		if id := strings.Join(strings.Fields(attr(n, "id")), ""); validField(id) && !t.seenAnchors[id] {
			if t.seenAnchors == nil {
				t.seenAnchors = make(map[string]bool)
			}
			t.seenAnchors[id] = true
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
	count, eligible := 0, false
	for _, r := range t.runes {
		if r == ' ' || IsCJKDelimiter(r) {
			if eligible {
				count++
			}
			eligible = false
		} else if IsCJKRune(r) {
			if eligible {
				count++
				eligible = false
			}
			count++
		} else if !eligible && isTokenRune(r) {
			eligible = true
		}
	}
	if eligible {
		count++
	}
	out.Tokens = make([]Token, 0, count)
	var tokenStarts []int
	if len(t.anchors) > 0 {
		tokenStarts = make([]int, 0, count)
	}
	byteOffset := 0
	for i := 0; i < len(t.runes); {
		r := t.runes[i]
		if r == ' ' || IsCJKDelimiter(r) {
			byteOffset += utf8.RuneLen(r)
			i++
			continue
		}
		if IsCJKRune(r) {
			j := i + 1
			endByte := byteOffset + utf8.RuneLen(r)
			for j < len(t.runes) && unicode.IsMark(t.runes[j]) {
				endByte += utf8.RuneLen(t.runes[j])
				j++
			}
			weight, origin := t.styles[i].unpack()
			out.Tokens = append(out.Tokens, Token{Text: out.DisplayText[byteOffset:endByte], Start: uint32(byteOffset), End: uint32(endByte), Position: uint32(len(out.Tokens)), Weight: weight, Origin: origin})
			if len(t.anchors) > 0 {
				tokenStarts = append(tokenStarts, i)
			}
			i, byteOffset = j, endByte
			continue
		}
		j, first, endByte := i, -1, byteOffset
		for j < len(t.runes) && t.runes[j] != ' ' && !IsCJKDelimiter(t.runes[j]) && !IsCJKRune(t.runes[j]) {
			if first < 0 && isTokenRune(t.runes[j]) {
				first = j
			}
			endByte += utf8.RuneLen(t.runes[j])
			j++
		}
		if first >= 0 {
			weight, origin := t.styles[first].unpack()
			out.Tokens = append(out.Tokens, Token{Text: out.DisplayText[byteOffset:endByte], Start: uint32(byteOffset), End: uint32(endByte), Position: uint32(len(out.Tokens)), Weight: weight, Origin: origin})
			if len(t.anchors) > 0 {
				tokenStarts = append(tokenStarts, i)
			}
		}
		i, byteOffset = j, endByte
	}
	for _, ref := range t.anchors {
		out.Anchors = append(out.Anchors, Anchor{ID: ref.id, Element: ref.element, Text: strings.TrimSpace(string(t.runes[ref.start:ref.end])), StartPosition: uint32(sort.SearchInts(tokenStarts, ref.start)), EndPosition: uint32(sort.SearchInts(tokenStarts, ref.end))})
	}
}

// isTokenRune reports runes that make a space-delimited run a display token.
func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || unicode.Is(unicode.So, r)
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

// contentRoots returns the outermost non-excluded marked body elements in
// document order, or the non-excluded <body> when no eligible element is marked.
func contentRoots(doc *html.Node) []*html.Node {
	var roots []*html.Node
	var body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && excluded(n) {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Body {
			body = n
		}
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
	if body != nil {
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
	if alwaysExcluded(n) {
		return true
	}
	_, ignored := dataAttr(n, "ignore")
	return ignored
}

// alwaysExcluded reports the TSURI-002.2 elements that never contribute text.
func alwaysExcluded(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Head, atom.Style, atom.Script, atom.Noscript, atom.Label, atom.Form,
		atom.Svg, atom.Footer, atom.Nav, atom.Iframe, atom.Template:
		return true
	}
	return n.Namespace == "svg" && n.Data == "svg"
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
