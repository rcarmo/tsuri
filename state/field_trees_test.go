package state

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFieldCheckpointStructuralValidation(t *testing.T) {
	fixture := func() *FieldTrees {
		d := format.Descriptor{Kind: format.KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}
		return &FieldTrees{Layout: FieldTreesLayout, Metadata: []string{"description"}, Roots: map[string][]format.FieldRoot{"en": {{Name: "body", Documents: 2, QueryStats: d}, {Name: "meta:description", Documents: 1, QueryStats: d}, {Name: "title", Documents: 2, QueryStats: d}}}, Objects: map[string]uint32{d.Path(): 1}}
	}
	if err := validateFieldTrees(fixture()); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing-body", "missing-title", "title-count", "metadata-count", "zero-stats", "layout", "digest", "path", "selection"} {
		t.Run(mode, func(t *testing.T) {
			f := fixture()
			switch mode {
			case "missing-body":
				f.Roots["en"] = f.Roots["en"][1:]
			case "missing-title":
				f.Roots["en"] = f.Roots["en"][:2]
			case "title-count":
				f.Roots["en"][2].Documents = 1
			case "metadata-count":
				f.Roots["en"][1].Documents = 3
			case "zero-stats":
				f.Roots["en"][0].QueryStats = format.Descriptor{}
			case "layout":
				f.Layout = "unknown"
			case "digest":
				f.Roots["en"][0].QueryStats.Digest = strings.Repeat("A", 64)
			case "path":
				f.Objects["objects/../a"] = 1
			case "selection":
				f.Metadata = []string{"title"}
			}
			if err := validateFieldTrees(f); err == nil {
				t.Fatalf("accepted structural fault %s", mode)
			}
		})
	}
}
