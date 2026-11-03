package browsercore

import (
	"context"
	"encoding/json"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

func TestFieldDataWire(t *testing.T) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="title:heron 🐟 &lt;tag&gt;" data-tsuri-meta-description="unused">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	e.Fields.Meta["description"] = "heron <tag>"
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "wire-fields", Revision: 1, Metadata: []string{"description"}}, []index.Document{{ID: 0, URL: "/a", Title: "consumer title", Extraction: e}})
	if err != nil {
		t.Fatal(err)
	}
	files, err := generationFiles(g)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := search.Open(context.Background(), &browserMapFetcher{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := engine.Search(context.Background(), "heron", "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("field wire query: %+v %v", hits, err)
	}
	r, fragment, err := engine.Data(context.Background(), hits[0].Reference())
	if err != nil {
		t.Fatal(err)
	}
	data, err := Data(r, fragment)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Title  string `json:"title"`
		Fields []struct {
			Field      string         `json:"field"`
			Excerpt    string         `json:"excerpt"`
			Highlights []search.Range `json:"highlights"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Title != "heron 🐟 <tag>" || len(wire.Fields) != 2 || wire.Fields[0].Field != "meta:description" || wire.Fields[0].Excerpt != "heron <tag>" || wire.Fields[1].Field != "title" || len(wire.Fields[1].Highlights) != 1 || wire.Fields[1].Highlights[0] != (search.Range{Start: 0, End: 5}) {
		t.Fatalf("A-SC029-041 lazy field wire: %s", raw)
	}
	if string(raw) == "" || fragment == nil || len(fragment.Spans) != 2 {
		t.Fatal("invalid body fixture")
	}
	fragment.Title = "consumer title"
	for i := range fragment.Meta {
		if fragment.Meta[i].Key == "description" {
			fragment.Meta[i].Value = "changed field length now"
		}
	}
	if data, err := Data(r, fragment); err == nil || data.URL != "" || data.Fields != nil {
		t.Fatal("partial invalid field wire data")
	}
}
