package analysis

import (
	"errors"
	"reflect"
	"strings"
	"testing"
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
