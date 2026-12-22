package publish

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
)

func FuzzPublicTransitions(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 1, 4, 2})
	f.Add([]byte{9, 10, 12})
	f.Fuzz(func(t *testing.T, operations []byte) {
		if len(operations) > 4 {
			return
		}
		s, p, doc, o := preparedEnvelope(t)
		provePublic(t, s, p)
		if err := CheckPlan(context.Background(), s, p); err != nil {
			t.Fatal(err)
		}
		fixtureCommit(t, s, p)
		o.Client = nil
		for step, op := range operations {
			d := doc
			d.SourceKey = string(rune('a' + op%3))
			d.URL = "/" + d.SourceKey
			d.Title = string(rune('A' + step))
			if op&16 != 0 {
				text, err := analysis.ExtractText("ola mundo", "pt", 24)
				if err != nil {
					t.Fatal(err)
				}
				d.Extraction = text
			}
			if op&32 != 0 {
				d.Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"one", "two"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "3"}}}
			}
			changes := build.ChangeSet{Changes: []build.Change{{Upsert: &d}}}
			if op&4 != 0 {
				changes.Changes = []build.Change{{Remove: d.SourceKey}}
			}
			changes.Complete = op&8 != 0
			p = nextPrivate(t, s, changes, o)
			provePublic(t, s, p)
			if err := CheckPlan(context.Background(), s, p); err != nil {
				t.Fatal(err)
			}
			if !p.Unchanged {
				fixtureCommit(t, s, p)
			}
		}
	})
}
func TestPublicReadOnlyErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s, p, doc, o := preparedEnvelope(t)
	fixtureCommit(t, s, p)
	o.Client = nil
	doc.Title = "different"
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	private, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	before := objectFiles(t, s)
	_, err = checkPublic(context.Background(), s.Fetch, p, e, private)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, objectFiles(t, s)) {
		t.Fatal("public proof changed source")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = checkPublic(ctx, s.Fetch, p, e, private); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sentinel := errors.New("source read failure")
	fetch := func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }
	if _, err = checkPublic(context.Background(), fetch, p, e, private); !errors.Is(err, sentinel) {
		t.Fatal("source read failure hidden", err)
	}
}
