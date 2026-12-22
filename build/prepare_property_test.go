package build

import (
	"fmt"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func FuzzPrepareSequences(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 0, 1, 0, 1, 2, 2, 0, 3, 3, 0, 1, 1, 1, 4, 0, 1, 5, 5, 0, 6})
	f.Add([]byte{0, 0, 1, 0, 1, 2, 0, 2, 3, 4, 1, 2, 5, 0, 0, 1, 0, 0, 0, 0, 5})
	f.Add([]byte{6, 0, 2, 0, 1, 3, 5, 0, 0, 3, 0, 1, 4, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 30 {
			data = data[:30]
		}
		s := prepareStore(t)
		o := prepareOptions()
		live := map[string]Document{}
		for i := 0; i+2 < len(data); i += 3 {
			action := data[i] % 7
			key := fmt.Sprintf("/key%d", data[i+1]%8)
			doc, exists := live[key]
			if !exists {
				doc = document(t, key)
				doc.URL = key
			}
			doc.Title = fmt.Sprintf("Title %d", data[i+2])
			changes := ChangeSet{}
			switch action {
			case 0, 2, 6:
				if action == 2 {
					doc.URL = "/replacement" + key
					doc.Extraction.Language = "pt"
				}
				if action == 6 {
					e, err := analysis.ExtractText(fmt.Sprintf("replacement body %d", data[i+2]), "en", 24)
					if err != nil {
						t.Fatal(err)
					}
					doc.Extraction = e
				}
				live[key] = doc
				changes = upserts(doc)
			case 1:
				delete(live, key)
				changes.Changes = []Change{{Remove: key}}
			case 3:
				keys := ordered(live)
				if len(keys) > 1 {
					a, b := keys[int(data[i+1])%len(keys)], keys[int(data[i+2])%len(keys)]
					da, db := live[a], live[b]
					da.URL, db.URL = db.URL, da.URL
					live[a], live[b] = da, db
					changes = upserts(da)
					if a != b {
						changes.Changes = append(changes.Changes, Change{Upsert: &db})
					}
				}
			case 4:
				for _, k := range ordered(live) {
					if k != key && len(live) > 1 {
						delete(live, k)
						break
					}
				}
				changes.Complete = true
				for _, k := range ordered(live) {
					d := live[k]
					changes.Changes = append(changes.Changes, Change{Upsert: &d})
				}
			case 5:
				if slices.Equal(o.Config.Metadata, []string{"a"}) {
					o.Config.Metadata = []string{"a", "z"}
				} else {
					o.Config.Metadata = []string{"a"}
				}
				changes.Complete = true
				for _, k := range ordered(live) {
					d := live[k]
					changes.Changes = append(changes.Changes, Change{Upsert: &d})
				}
			}
			// Generated URL edits can collide after swaps. Such requests are rejected
			// before use; retain the independently tracked live set for valid batches.
			urls := map[string]bool{}
			unique := true
			for _, d := range live {
				if urls[d.URL] {
					unique = false
				}
				urls[d.URL] = true
			}
			if !unique {
				return
			}
			p := prepareRequired(t, s, changes, o)
			final := []Document{}
			for _, k := range ordered(live) {
				final = append(final, live[k])
			}
			requirePreparedRoots(t, s, p, final)
			requireExactPlanDelta(t, p)
			if !p.Unchanged {
				commitPrepared(t, s, p)
			}
		}
	})
}
