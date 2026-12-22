package build

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/state"
)

func FuzzComposeProfiles(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	for _, seed := range [][]byte{{0}, {255}, {3, 7, 11, 15, 19, 23, 27, 31}, {2, 6, 10, 14}, {1, 5, 9, 13, 17, 21, 25, 29}} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 {
			return
		}
		config := state.Config{Metadata: []string{"a", "z"}}
		docs := make([]assignedDocument, 8)
		for i := range docs {
			d := document(t, fmt.Sprintf("doc-%d", i))
			if i%3 == 0 {
				d.Extraction.Language = "pt"
			}
			docs[i] = assignedDocument{uint32(i * 5), d}
		}
		before := completeGeneration(t, config, docs)
		records := contributionRecords(t, config, before, docs)
		final := make([]assignedDocument, 0, len(docs)+1)
		edits := make([]documentEdit, 0, len(docs)+1)
		analysed := uint64(0)
		for i, old := range docs {
			control := data[i%len(data)]
			if control&1 == 0 {
				final = append(final, old)
				continue
			}
			row := records[old.id]
			if control&2 == 0 {
				edits = append(edits, assignedEdit(t, config, old.id, &row, nil))
				continue
			}
			d, err := normaliseDocument(old.doc)
			if err != nil {
				t.Fatal(err)
			}
			switch (control >> 2) % 5 {
			case 0:
				if d.Extraction.Language == "en" {
					d.Extraction.Language = "pt"
				} else {
					d.Extraction.Language = "en"
				}
			case 1:
				delete(d.Extraction.Fields.Meta, "a")
				d.Extraction.Fields.Meta["z"] = fmt.Sprintf("words %d", control)
			case 2:
				d.Title = fmt.Sprintf("Changed %d", control)
				d.Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortNumber, Value: fmt.Sprint(control)}
			case 3:
				d.Extraction.Fields.Filters = map[string][]string{"tag": {fmt.Sprintf("tag-%d", control%7), "common", "common"}}
			case 4:
				e, err := analysis.ExtractText("alpha beta gamma", "en", 24)
				if err != nil {
					t.Fatal(err)
				}
				e.Language = d.Extraction.Language
				e.Fields = d.Extraction.Fields
				d.Extraction = e
			}
			edits = append(edits, assignedEdit(t, config, old.id, &row, &d))
			final = append(final, assignedDocument{old.id, d})
			analysed++
		}
		if data[0]&2 != 0 {
			d := document(t, "extra")
			edits = append(edits, assignedEdit(t, config, ^uint32(0), nil, &d))
			final = append(final, assignedDocument{^uint32(0), d})
			analysed++
		}
		got, err := composeProfiles(context.Background(), generationFetch(before), config, before.Manifest.Profiles, edits)
		if err != nil {
			t.Fatal(err)
		}
		requireProfileDelta(t, config, before, final, got)
		if got.Analysed != analysed || uint64(len(got.Records)) != analysed {
			t.Fatal("composition analysed unchanged or missing documents")
		}
	})
}
