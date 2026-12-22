package publish

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
)

func FuzzPrivateTransitions(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 1, 3, 0, 4, 2})
	f.Add([]byte{1, 3, 2, 0, 0})
	f.Fuzz(func(t *testing.T, operations []byte) {
		if len(operations) > 6 {
			return
		}
		s, p, doc, o := preparedEnvelope(t)
		provePrivate(t, s, p)
		fixtureCommit(t, s, p)
		o.Client = nil
		for step, op := range operations {
			d := doc
			d.SourceKey = string(rune('a' + op%3))
			d.URL = "/" + d.SourceKey
			d.Title = string(rune('A' + step))
			changes := build.ChangeSet{Changes: []build.Change{{Upsert: &d}}}
			if op&4 != 0 {
				changes.Changes = []build.Change{{Remove: d.SourceKey}}
			}
			if op&8 != 0 {
				changes.Complete = true
			}
			p = nextPrivate(t, s, changes, o)
			provePrivate(t, s, p)
			if !p.Unchanged {
				fixtureCommit(t, s, p)
			}
		}
	})
}
func TestPrivateReadFailuresAndCancellation(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s, p, doc, o := preparedEnvelope(t)
	fixtureCommit(t, s, p)
	o.Client = nil
	doc.Title = "change"
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = checkPrivate(ctx, s.Fetch, p, e); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sentinel := errors.New("read failure")
	badRead := func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }
	if _, err = checkPrivate(context.Background(), badRead, p, e); !errors.Is(err, sentinel) {
		t.Fatal("source error was hidden", err)
	}
}
