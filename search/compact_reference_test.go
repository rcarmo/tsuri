package search

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestCompactSearchAvoidsDisplayLoads(t *testing.T) {
	e, f := queryCursorFixture(t)
	resp, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en"})
	if err != nil || len(resp.Results) != 3 {
		t.Fatalf("query: %+v %v", resp, err)
	}
	for _, r := range resp.Results {
		if r.URL != "" || r.fragment != (format.Descriptor{}) {
			t.Fatalf("eager display result: %+v", r)
		}
		if r.profile != "en" || r.wordCount == 0 {
			t.Fatalf("missing query metadata: %+v", r)
		}
	}
	lang, _ := e.manifest.Language("en")
	for _, p := range f.Requests {
		if p == e.manifest.Documents.Path() || (lang.QueryValues != nil && p == lang.QueryValues.Path()) || (lang.FragmentRefs != nil && p == lang.FragmentRefs.Path()) || strings.HasPrefix(p, "fragments/") {
			t.Fatalf("search fetched display root or fragment %s", p)
		}
	}
	r, fr, err := e.Data(context.Background(), resp.Results[0].Reference())
	if err != nil || r.URL == "" || fr.URL != r.URL {
		t.Fatalf("lazy data: %+v %+v %v", r, fr, err)
	}
}

func TestCompactOrderUsesDocumentID(t *testing.T) {
	e := &Engine{manifest: &format.Manifest{Sorts: map[string]string{"rank": format.SortNumber}}}
	for _, s := range []*Sort{nil, {Field: "rank"}, {Field: "rank", Descending: true}} {
		rs := []Result{{DocID: 9, URL: "/a", Score: 1}, {DocID: 2, URL: "/z", Score: 1}}
		if err := e.order(rs, s); err != nil {
			t.Fatal(err)
		}
		if rs[0].DocID != 2 {
			t.Fatalf("tie order %+v", rs)
		}
	}
}

func TestCompactReferenceOmitsDisplayURL(t *testing.T) {
	e, _ := queryCursorFixture(t)
	resp, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en"})
	if err != nil || len(resp.Results) != 3 {
		t.Fatal(err)
	}
	ref := resp.Results[0].Reference()
	b, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["u"]; present {
		t.Fatal("reference includes display URL", string(b))
	}
	resolved, fragment, err := e.Data(context.Background(), ref)
	if err != nil || resolved.URL != "/a" || fragment.URL != "/a" {
		t.Fatalf("lazy URL: %+v %+v %v", resolved, fragment, err)
	}
}
