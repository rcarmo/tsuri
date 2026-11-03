package browsercore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var actual, expected any
	if err := json.Unmarshal(b, &actual); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("JSON\ngot  %s\nwant %s", b, want)
	}
}

func TestQueryWire(t *testing.T) {
	assertJSON(t, Query(search.Response{}), `{"total":0,"results":[],"facets":{}}`)
	r := search.Result{DocID: 7, URL: "/a", Score: 2.5, Positions: []uint32{0, 2}, Weights: []float64{24, 7}}
	v := Query(search.Response{Total: 1, Results: []search.Result{r}, Facets: map[string]map[string]int{"tag": {"fish": 1, "empty": 0}}})
	r.Positions[0] = 99
	r.Weights[0] = 99
	assertJSON(t, v, `{"total":1,"results":[{"doc":7,"url":"/a","score":2.5,"ref":{"d":7,"p":[0,2],"w":[24,7],"l":"","n":0,"g":"","f":null}}],"facets":{"tag":{"fish":1,"empty":0}}}`)
}

func TestDataWire(t *testing.T) {
	f := &format.Fragment{DocID: 7, URL: "/a", Title: "Fish", Text: "Hi 🐟 fish", Spans: []format.Span{{Start: 0, End: 2}, {Start: 3, End: 7}, {Start: 8, End: 12}}, Anchors: []format.Anchor{{ID: "section", Text: "Section", Start: 0, End: 3, Element: "h2"}}}
	r := search.Result{DocID: 7, URL: "/a", Positions: []uint32{1}, Weights: []float64{24}}
	d, err := Data(r, f)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, d, `{"url":"/a","title":"Fish","excerpt":"Hi 🐟 fish","highlights":[{"start":3,"end":5}],"subResults":[{"id":"section","title":"Section","url":"/a#section","excerpt":"Hi 🐟 fish","highlights":[{"start":3,"end":5}]}]}`)
	d, err = Data(search.Result{URL: "/empty"}, &format.Fragment{URL: "/empty"})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, d, `{"url":"/empty","title":"","excerpt":"","highlights":[],"subResults":[]}`)
}

func TestWireParsing(t *testing.T) {
	r, err := ParseRequest("fish", "")
	if err != nil || r.Text != "fish" || r.Profile != "" || r.Filters != nil || r.Sort != nil || r.Facets {
		t.Fatalf("empty options: %#v %v", r, err)
	}
	r, err = ParseRequest("fish", `{"profile":"en","filters":[{"Field":"tag","Any":["blue"],"All":["fish"],"None":["red"]}],"sort":{"Field":"rank","Descending":true},"facets":true}`)
	want := search.Request{Text: "fish", Profile: "en", Filters: []search.Filter{{Field: "tag", Any: []string{"blue"}, All: []string{"fish"}, None: []string{"red"}}}, Sort: &search.Sort{Field: "rank", Descending: true}, Facets: true}
	if err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("options: %#v %v", r, err)
	}
	ref, err := ParseReference(`{"d":7,"p":[0],"w":[24],"l":"en","n":1,"g":"g"}`)
	if err != nil || !reflect.DeepEqual(ref, search.ResultReference{DocID: 7, Positions: []uint32{0}, Weights: []float64{24}, Profile: "en", WordCount: 1, Generation: "g"}) {
		t.Fatalf("reference: %#v %v", ref, err)
	}
	for _, tc := range []struct {
		name, prefix string
		parse        func() error
	}{
		{"options", "search options: ", func() error { _, e := ParseRequest("fish", "{"); return e }},
		{"reference", "result reference: ", func() error { _, e := ParseReference("{"); return e }},
		{"extraction", "extraction: ", func() error { _, e := AnalyseDocument("{"); return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := tc.parse()
			var fe *format.Error
			if !errors.As(e, &fe) || ErrorCode(e) != "invalid" || !strings.HasPrefix(fe.Message, tc.prefix) {
				t.Fatalf("parse error: %v", e)
			}
		})
	}
}

func TestFetchErrorWire(t *testing.T) {
	missing := FetchError("not_found", "objects/missing")
	if !errors.Is(missing, fs.ErrNotExist) || ErrorCode(missing) != "not_found" || missing.Error() != "objects/missing: file does not exist" {
		t.Fatalf("404: %v", missing)
	}
	size := FetchError("size_limit", "too big")
	var fe *format.Error
	if !errors.As(size, &fe) || fe.Code != format.CodeSize || fe.Message != "too big" || ErrorCode(size) != "size_limit" {
		t.Fatalf("size: %v", size)
	}
	host := FetchError("fetch_failed", "network")
	if host.Error() != "fetch_failed: network" || ErrorCode(fmt.Errorf("wrapped: %w", host)) != "fetch_failed" {
		t.Fatal(host)
	}
	outer := &search.Error{Code: search.CodeFetch, Path: "objects/x", Err: size}
	if ErrorCode(outer) != "fetch" {
		t.Fatalf("outer code: %s", ErrorCode(outer))
	}
	if ErrorCode(errors.New("other")) != "failed" {
		t.Fatal("unknown error code")
	}
}

// Synthetic Results have no private generation stamp; engine tests cover stamps.
// Fixture creation stays outside benchmark timing. JSON benchmark includes conversion.
func queryFixture(n int) search.Response {
	r := search.Response{Results: make([]search.Result, n)}
	for i := range r.Results {
		r.Results[i] = search.Result{DocID: uint32(i), URL: "/fish", Score: 1, Positions: []uint32{0, 2, 4}, Weights: []float64{24, 7, 24}}
	}
	return r
}

var wireSink any
var wireBytes []byte

func BenchmarkQueryWire(b *testing.B) {
	for _, n := range []int{0, 1, 100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r := queryFixture(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				wireSink = Query(r)
			}
		})
	}
}
func BenchmarkQueryWireJSON(b *testing.B) {
	r := queryFixture(100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var err error
		wireBytes, err = json.Marshal(Query(r))
		if err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkDataWire(b *testing.B) {
	f := &format.Fragment{DocID: 7, URL: "/a", Title: "Fish", Text: "Hi 🐟 fish", Spans: []format.Span{{Start: 0, End: 2}, {Start: 3, End: 7}, {Start: 8, End: 12}}, Anchors: []format.Anchor{{ID: "s", Text: "Section", Start: 0, End: 3, Element: "h2"}}}
	r := search.Result{DocID: 7, URL: "/a", Positions: []uint32{1}, Weights: []float64{24}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d, err := Data(r, f)
		if err != nil {
			b.Fatal(err)
		}
		wireSink = d
	}
}
