package analysis

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func terms(e Extraction) []string {
	out := make([]string, len(e.Tokens))
	for i, tok := range e.Tokens {
		out[i] = tok.Text
	}
	return out
}

func extract(t *testing.T, document string) Extraction {
	t.Helper()
	e, err := ExtractHTML("doc", []byte(document))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TSURI-002.1: without a marked root, <body> is the content root.
func TestBodyFallback(t *testing.T) {
	e := extract(t, `<html><body><p>Plain body</p></body></html>`)
	if want := []string{"Plain", "body"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.1: marked roots replace <body>; nested marks stay in the outer root.
func TestMarkedRoots(t *testing.T) {
	e := extract(t, `<body><nav>Menu</nav><main data-tsuri-body>One <div data-pagefind-body>Two</div></main><footer>Foot</footer><section data-pagefind-body>Three</section></body>`)
	if want := []string{"One", "Two", "Three"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.2: ignore markers exclude whole subtrees, including nested content.
func TestIgnoredSubtrees(t *testing.T) {
	e := extract(t, `<body>Keep<div data-tsuri-ignore><p>drop <b>deep</b></p></div><noscript>drop</noscript><template>drop</template> end</body>`)
	if want := []string{"Keep", "end"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.3 and TSURI-002.4: whitespace collapses; blocks and <br> separate tokens.
func TestBoundaries(t *testing.T) {
	e := extract(t, "<body><p>a\u00a0\t b</p><p>c</p>d<br>e<b>f</b></body>")
	if e.DisplayText != "a b c d ef" {
		t.Fatalf("display = %q", e.DisplayText)
	}
	if want := []string{"a", "b", "c", "d", "ef"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.6: tokens are space-delimited runs with a letter, number, mark or
// symbol; punctuation-only runs stay in display text without a position.
func TestTokens(t *testing.T) {
	e := extract(t, "<body>Café &amp; ÁRVORE x2-y 🎣 -- ½</body>")
	if want := []string{"Café", "ÁRVORE", "x2-y", "🎣", "½"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("tokens = %v, want %v", terms(e), want)
	}
	if e.DisplayText != "Café & ÁRVORE x2-y 🎣 -- ½" {
		t.Fatalf("display = %q", e.DisplayText)
	}
	for i, tok := range e.Tokens {
		if tok.Position != uint32(i) || e.DisplayText[tok.Start:tok.End] != tok.Text {
			t.Fatalf("token %d = %+v", i, tok)
		}
	}
	if tok := e.Tokens[1]; tok.Start != 8 || tok.End != 15 {
		t.Fatalf("UTF-8 byte span = %+v", tok)
	}
}

// TSURI-002.7: headings use level weights unless an explicit weight encloses them.
func TestHeadingWeights(t *testing.T) {
	e := extract(t, `<body><h1>a</h1><h2>b</h2><h3>c</h3><h4>d</h4><h5>e</h5><h6>f</h6><div data-pagefind-weight="0.5"><h1>g</h1></div>h</body>`)
	want := []uint8{168, 144, 120, 96, 72, 48, 12, 24}
	for i, o := range e.Tokens {
		if o.Weight != want[i] {
			t.Fatalf("occurrence %d = %+v, want weight %d", i, o, want[i])
		}
	}
	if e.Tokens[6].Origin != "heading" || e.Tokens[7].Origin != "body" {
		t.Fatalf("origins = %+v", e.Tokens)
	}
}

// TSURI-002.8: explicit weights are clamped multiples of body weight.
func TestExplicitWeights(t *testing.T) {
	cases := map[string]uint8{"1": 24, "2": 48, "10": 240, "99": 240, "0": 0, "-1": 0, "0.01": 1, "bad": 24, "NaN": 24}
	for raw, want := range cases {
		if got := explicitWeight(raw); got != want {
			t.Errorf("explicitWeight(%q) = %d, want %d", raw, got, want)
		}
	}
	e := extract(t, `<body><span data-tsuri-weight="3" data-pagefind-weight="1">x</span></body>`)
	if e.Tokens[0].Weight != 72 {
		t.Fatalf("data-tsuri-weight precedence: %+v", e.Tokens[0])
	}
}

// TSURI-002.5: attribute values are indexed only when listed by index-attrs.
func TestIndexAttributes(t *testing.T) {
	e := extract(t, `<body><img alt="hidden"><p data-pagefind-index-attrs="title, aria-label" title="first" aria-label="second">own</p></body>`)
	if want := []string{"first", "second", "own"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
	if e.Tokens[0].Origin != "attribute" || e.Tokens[2].Origin != "body" {
		t.Fatalf("origins = %+v", e.Tokens)
	}
}

// TSURI-002.2: the default removal list and every ignore value exclude text.
func TestRemovedElements(t *testing.T) {
	e := extract(t, `<body>Keep<label>x</label><form>x</form><svg><text>x</text></svg><footer>x</footer><nav>x</nav><iframe>x</iframe><p data-pagefind-ignore="index">x</p><p data-pagefind-ignore="all">x</p><p data-pagefind-ignore="other">x</p><p data-tsuri-ignore>x</p> end</body>`)
	if want := []string{"Keep", "end"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.9: every element with an id inside a content root is an anchor,
// including nested and empty elements.
func TestAnchors(t *testing.T) {
	e := extract(t, `<body>lead<h2 id="s">Sub <i id="inner">head</i></h2><a id=" e mpty "></a><p>tail</p><div data-pagefind-ignore><span id="ignored">x</span></div></body>`)
	want := []Anchor{
		{ID: "s", Element: "h2", Text: "Sub head", StartPosition: 1, EndPosition: 3},
		{ID: "inner", Element: "i", Text: "head", StartPosition: 2, EndPosition: 3},
		{ID: "empty", Element: "a", Text: "", StartPosition: 3, EndPosition: 3},
	}
	if !reflect.DeepEqual(e.Anchors, want) {
		t.Fatalf("anchors = %+v, want %+v", e.Anchors, want)
	}
}

// TSURI-002.4: block boundaries include table cells.
func TestTableCellsSeparate(t *testing.T) {
	e := extract(t, `<body><table><tr><th>A</th><th>B</th></tr></table></body>`)
	if want := []string{"A", "B"}; !reflect.DeepEqual(terms(e), want) {
		t.Fatalf("terms = %v, want %v", terms(e), want)
	}
}

// TSURI-002.10: language falls back to "unknown".
func TestLanguage(t *testing.T) {
	if got := extract(t, `<html lang="PT-pt"><body>x</body></html>`).Language; got != "pt-pt" {
		t.Fatalf("language = %q", got)
	}
	if got := extract(t, `<html lang=" "><body>x</body></html>`).Language; got != "unknown" {
		t.Fatalf("language = %q", got)
	}
}

// TSURI-002.11: oversized input fails before parsing.
func TestSizeLimit(t *testing.T) {
	_, err := ExtractHTML("doc", []byte(strings.Repeat("a", MaxHTMLBytes+1)))
	if !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("err = %v", err)
	}
}

func TestEmptyDocument(t *testing.T) {
	e := extract(t, ``)
	if e.DisplayText != "" || len(e.Tokens) != 0 || e.Anchors == nil || e.Tokens == nil {
		t.Fatalf("empty extraction = %+v", e)
	}
}

// TSURI-002.1–002.2: exclusion applies before marked-root selection.
func TestMarkedRootsRespectExclusions(t *testing.T) {
	hidden := `<div data-tsuri-body id="hidden" data-tsuri-index-attrs="title" title="secret">Hidden</div>`
	cases := []struct {
		name, excluded string
	}{
		{"tsuri-ignore", `<div data-tsuri-ignore>` + hidden + `</div>`},
		{"pagefind-ignore", `<div data-pagefind-ignore="index">` + hidden + `</div>`},
		{"unknown-ignore", `<div data-tsuri-ignore="other">` + hidden + `</div>`},
		{"nav", `<nav>` + hidden + `</nav>`},
		{"footer", `<footer>` + hidden + `</footer>`},
		{"form", `<form>` + hidden + `</form>`},
		{"label", `<label>` + hidden + `</label>`},
		{"template", `<template>` + hidden + `</template>`},
		{"svg", `<svg><foreignObject>` + hidden + `</foreignObject></svg>`},
		{"self-ignored", `<div data-tsuri-body data-tsuri-ignore>Hidden</div>`},
		{"self-nav", `<nav data-pagefind-body>Hidden</nav>`},
		{"self-script", `<script data-tsuri-body>Hidden</script>`},
		{"self-style", `<style data-tsuri-body>Hidden</style>`},
		{"self-noscript", `<noscript data-tsuri-body>Hidden</noscript>`},
		{"self-iframe", `<iframe data-tsuri-body>Hidden</iframe>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, marked := range []bool{false, true} {
				name := "fallback"
				visible, want := `<p id="keep">Keep</p><p>end</p>`, "Keep end"
				anchors := []Anchor{{ID: "keep", Element: "p", Text: "Keep", StartPosition: 0, EndPosition: 1}}
				if marked {
					name = "marked-sibling"
					visible += `<main data-pagefind-body id="selected">Selected</main>`
					want = "Selected"
					anchors = []Anchor{{ID: "selected", Element: "main", Text: "Selected", StartPosition: 0, EndPosition: 1}}
				}
				t.Run(name, func(t *testing.T) {
					e := extract(t, "<body>"+c.excluded+visible+"</body>")
					if e.DisplayText != want {
						t.Fatalf("display = %q, want %q", e.DisplayText, want)
					}
					if !reflect.DeepEqual(e.Anchors, anchors) {
						t.Fatalf("anchors = %+v, want %+v", e.Anchors, anchors)
					}
					if !reflect.DeepEqual(terms(e), strings.Fields(want)) {
						t.Fatalf("tokens = %+v, want %q", e.Tokens, want)
					}
				})
			}
		})
	}
}

func TestExcludedDocumentAncestors(t *testing.T) {
	for _, document := range []string{
		`<html data-tsuri-ignore><body>Hidden</body></html>`,
		`<html data-pagefind-ignore><body><main data-tsuri-body>Hidden</main></body></html>`,
		`<body data-tsuri-ignore><main data-pagefind-body>Hidden</main></body>`,
	} {
		e := extract(t, document)
		if e.DisplayText != "" || len(e.Tokens) != 0 || len(e.Anchors) != 0 {
			t.Errorf("excluded ancestor in %q: %+v", document, e)
		}
	}
}

func TestExcludedMarksDoNotSuppressFields(t *testing.T) {
	e := extract(t, `<body><div data-tsuri-ignore><main data-tsuri-body data-tsuri-meta="author:Jane" data-tsuri-filter="kind:note" data-tsuri-sort="rank:2">Hidden</main></div><p>Keep</p></body>`)
	want := &Fields{Meta: map[string]string{"author": "Jane"}, Filters: map[string][]string{"kind": {"note"}}, Sorts: map[string]SortValue{"rank": {Type: SortNumber, Value: "2"}}}
	if e.DisplayText != "Keep" || !reflect.DeepEqual(e.Fields, want) {
		t.Fatalf("display = %q, fields = %+v, want Keep and %+v", e.DisplayText, e.Fields, want)
	}
}

func TestTextStyleStorage(t *testing.T) {
	var accumulator text
	accumulator.add(strings.Repeat("a", 100000), style{weight: 24, origin: originBody})
	if got := cap(accumulator.styles) * int(unsafe.Sizeof(accumulator.styles[0])); got > 4*len(accumulator.runes)+1024 {
		t.Fatalf("temporary style capacity = %d bytes for %d runes", got, len(accumulator.runes))
	}
	e := extract(t, `<body><span data-tsuri-weight="2">!<b>é</b></span><i data-tsuri-weight="3">cho</i> <h2 id="a">🐟 <span data-tsuri-weight="0">zero</span></h2></body>`)
	want := []Token{
		{Text: "!écho", Start: 0, End: 6, Position: 0, Weight: 48, Origin: originBody},
		{Text: "🐟", Start: 7, End: 11, Position: 1, Weight: 144, Origin: originHeading},
		{Text: "zero", Start: 12, End: 16, Position: 2, Weight: 0, Origin: originHeading},
	}
	if !reflect.DeepEqual(e.Tokens, want) {
		t.Fatalf("tokens = %+v, want %+v", e.Tokens, want)
	}
	if len(e.Anchors) != 1 || e.Anchors[0] != (Anchor{ID: "a", Element: "h2", Text: "🐟 zero", StartPosition: 1, EndPosition: 3}) {
		t.Fatalf("anchors = %+v", e.Anchors)
	}
}

func TestDuplicateAnchorsKeepFirst(t *testing.T) {
	e := extract(t, `<body><main data-tsuri-body><h2 id=" a b ">First heading</h2><div id="ab">Duplicate div</div></main><section data-tsuri-body><h3 id="ab">Duplicate heading</h3><h2 id="next">Next heading</h2><h3 id="next">Another duplicate</h3></section></body>`)
	want := []Anchor{
		{ID: "ab", Element: "h2", Text: "First heading", StartPosition: 0, EndPosition: 2},
		{ID: "next", Element: "h2", Text: "Next heading", StartPosition: 6, EndPosition: 8},
	}
	if !reflect.DeepEqual(e.Anchors, want) {
		t.Fatalf("anchors = %+v, want %+v", e.Anchors, want)
	}
}

func TestAnchorRejectsNULInID(t *testing.T) {
	// The HTML5 parser replaces literal NUL with U+FFFD in attribute values.
	// Exercise the extraction rule at the node boundary where a NUL can occur.
	n := &html.Node{Type: html.ElementNode, DataAtom: atom.H2, Data: "h2", Attr: []html.Attribute{{Key: "id", Val: "bad\x00id"}}}
	n.AppendChild(&html.Node{Type: html.TextNode, Data: "Heading"})
	var content text
	content.walk(n, style{weight: weightUnit, origin: originBody})
	var e Extraction
	content.finish(&e)
	if len(e.Anchors) != 0 || e.DisplayText != "Heading" {
		t.Fatalf("extraction with invalid ID = %+v", e)
	}
}

func TestExtractHTMLWithTitle(t *testing.T) {
	for _, tc := range []struct{ name, doc, title string }{
		{"first HTML title", "<head><template><svg><title>Foreign title</title></svg></template><title> \n Fisher &amp;  heron\u00a0 </title><title>Another title</title></head><body><p>Body text</p></body>", "Fisher & heron"},
		{"empty HTML title", "<head><title> \t</title><title>Fallback</title></head><body><p>Body text</p></body>", "Fallback"},
		{"body titles ignored", "<body><svg><title>SVG title</title></svg><p>Body text</p><title></title></body>", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, title, err := ExtractHTMLWithTitle("doc", []byte(tc.doc))
			if err != nil || title != tc.title || e.DisplayText != "Body text" || !reflect.DeepEqual(e, extract(t, tc.doc)) {
				t.Fatalf("extraction = %+v, title = %q, err = %v", e, title, err)
			}
		})
	}
}
