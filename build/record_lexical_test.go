package build

import (
	"context"
	"encoding/json"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"strings"
	"testing"
)

func TestRecordLexicalDelta(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(body string) *Upsert {
		ex, e := analysis.ExtractHTML("a", []byte("<html lang=en><body>"+body+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: "a", URL: "/a", Extraction: ex}
	}
	first, err := PrepareRecordLexical(ctx, s, parent, []Change{{Upsert: up("heron river")}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	parent, _, err = s.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	second, err := PrepareRecordLexical(ctx, s, parent, []Change{{Upsert: up("heron marsh")}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range second.Files {
		files[p] = b
	}
	next, _, err := s.CommitDelta(ctx, second.Delta)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Get(ctx, next.Root(), lexicalRecordKey("en", "body"))
	if err != nil {
		t.Fatal(err)
	}
	var root format.Descriptor
	if err = json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	var keys []string
	var visit func(format.Descriptor) error
	visit = func(d format.Descriptor) error {
		r, e := format.DecodeRecord(d, files[d.Path()])
		if e != nil {
			return e
		}
		for _, entry := range r.(*format.Directory).Entries {
			if entry.Kind == format.KindDirectory {
				if e = visit(entry.Descriptor()); e != nil {
					return e
				}
			} else {
				r, e := format.DecodeRecord(entry.Descriptor(), files[entry.Descriptor().Path()])
				if e != nil {
					return e
				}
				w := r.(*format.PostingsRoot)
				if w.Key != entry.Low || w.DF != 1 {
					t.Fatal("wrapper identity")
				}
				keys = append(keys, w.Key)
			}
		}
		return nil
	}
	if err = visit(root); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "heron,marsh" {
		t.Fatalf("keys %v", keys)
	}
	noop, err := PrepareRecordLexical(ctx, s, next, nil, nil, opt, source)
	if err != nil || noop.Delta.Root() != next.Root() || len(noop.Files) != 0 {
		t.Fatal("noop changed lexical roots")
	}
	last, err := PrepareRecordLexical(ctx, s, next, []Change{{Remove: "a"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, last.Delta.Root(), lexicalRecordKey("en", "body")); err == nil {
		t.Fatal("empty lexical root retained")
	}
}
