package search

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFieldReaderPublicAdmission(t *testing.T) {
	fixture, f := fieldQueryFixture(t)
	head, err := format.EncodeJSON(fixture.head)
	if err != nil {
		t.Fatal(err)
	}
	f.Files["head.json"] = head
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatalf("A-SC029-034 public v5 reader: %v", err)
	}
	r, err := e.Query(context.Background(), Request{Text: `"heron marsh"`, Profile: "en", Page: &Page{Limit: 20}})
	if err != nil || r.Total != 2 || len(r.Results) != 2 {
		t.Fatalf("public field query: %+v %v", r, err)
	}
	found := false
	for _, hit := range r.Results {
		if hit.DocID != 2 {
			continue
		}
		found = true
		resolved, fragment, err := e.Data(context.Background(), hit.Reference())
		if err != nil || resolved.URL != "/c" || fragment == nil {
			t.Fatalf("public field data: %+v %v", resolved, err)
		}
		displays, err := FieldDisplays(fragment, resolved.Locations, "en")
		if err != nil || displays["title"].Text != "heron marsh" {
			t.Fatalf("public field display: %+v %v", displays, err)
		}
	}
	if !found {
		t.Fatal("missing title-only document")
	}
	paths, err := Verify(context.Background(), f)
	if err != nil || len(paths) == 0 {
		t.Fatalf("public field verify: %v", err)
	}
	_, f = fieldQueryFixture(t)
	f.Files["head.json"] = head
	delete(f.Files, e.manifest.Languages[0].Fields[1].QueryStats.Path())
	if paths, err := Verify(context.Background(), f); err == nil || paths != nil {
		t.Fatal("public verify accepted missing field root")
	}
}
