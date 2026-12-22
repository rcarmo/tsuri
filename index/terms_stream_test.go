package index

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func occurrences(docs []FieldDocument) []TermOccurrence {
	var rows []TermOccurrence
	for _, d := range docs {
		for _, term := range d.Analysis.Terms {
			rows = append(rows, TermOccurrence{ID: d.ID, WordCount: d.Analysis.WordCount, Field: 0, Term: term})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Term.Key != rows[j].Term.Key {
			return rows[i].Term.Key < rows[j].Term.Key
		}
		return rows[i].ID < rows[j].ID
	})
	return rows
}

func occurrenceSource(rows []TermOccurrence) func() (TermOccurrence, bool, error) {
	i := 0
	return func() (TermOccurrence, bool, error) {
		if i == len(rows) {
			return TermOccurrence{}, false, nil
		}
		r := rows[i]
		i++
		return r, true, nil
	}
}

func TestStreamTermsCanonical(t *testing.T) {
	for _, count := range []int{0, 1, 200, 2000, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			docs := largeTerms(count)
			for i := range docs {
				docs[i].Analysis.WordCount = 8
				docs[i].Analysis.Terms = append(docs[i].Analysis.Terms,
					analysis.Term{Key: fmt.Sprintf("w:rare%05d", i), Surface: "café", Position: 1, Weight: 72, Origin: "heading", Kind: analysis.KindWord},
					analysis.Term{Key: "w:common", Surface: "common", Position: 0, Weight: 24, Origin: "body", Kind: analysis.KindWord},
					analysis.Term{Key: "w:common", Surface: "comum", Position: 2, Weight: 24, Origin: "attribute", Kind: analysis.KindCompound, Variant: true})
			}
			want, err := BuildTerms(context.Background(), "en", 0, docs)
			if err != nil {
				t.Fatal(err)
			}
			rows := occurrences(docs)
			original := append([]TermOccurrence(nil), rows...)
			objects := map[format.Digest]tree.Object{}
			root, err := BuildTermsStream(context.Background(), "en", occurrenceSource(rows), func(o tree.Object) error {
				objects[o.Descriptor.Digest] = o
				return nil
			})
			if err != nil || !reflect.DeepEqual(root, want.Root) {
				t.Fatalf("root differs: %v", err)
			}
			wantObjects := map[format.Digest]tree.Object{}
			for _, o := range want.Objects {
				wantObjects[o.Descriptor.Digest] = o
			}
			if !reflect.DeepEqual(objects, wantObjects) {
				t.Fatal("object bytes differ")
			}
			if !reflect.DeepEqual(rows, original) {
				t.Fatal("source data changed")
			}
		})
	}
}

func TestStreamTermsInlineBoundary(t *testing.T) {
	saved := tree.InlineLimit
	tree.InlineLimit = 4096
	defer func() { tree.InlineLimit = saved }()

	documents := largeTerms(409)
	for i := range 2 {
		documents[i].Analysis.WordCount = 25
	}
	documents[0].Analysis.Terms[0].Position = 24
	for _, chunked := range []bool{false, true} {
		if chunked {
			documents[1].Analysis.Terms[0].Position = 24
		}
		want, err := BuildTerms(context.Background(), "en", 0, documents)
		if err != nil {
			t.Fatal(err)
		}
		terms := readTerms(t, want)
		if len(terms) != 1 || terms[0].Body.Chunked != chunked {
			t.Fatalf("boundary fixture chunked=%v", chunked)
		}
		objects := map[format.Digest]tree.Object{}
		root, err := BuildTermsStream(context.Background(), "en", occurrenceSource(occurrences(documents)), func(o tree.Object) error {
			objects[o.Descriptor.Digest] = o
			return nil
		})
		expected := map[format.Digest]tree.Object{}
		for _, o := range want.Objects {
			expected[o.Descriptor.Digest] = o
		}
		if err != nil || !reflect.DeepEqual(root, want.Root) || !reflect.DeepEqual(objects, expected) {
			t.Fatalf("boundary chunked=%v differs: %v", chunked, err)
		}
	}
}

func TestStreamTermsEarlyEmission(t *testing.T) {
	rows := occurrences(largeTerms(5000))
	next := occurrenceSource(rows)
	read, first := 0, -1
	_, err := BuildTermsStream(context.Background(), "en", func() (TermOccurrence, bool, error) {
		r, ok, err := next()
		if ok {
			read++
		}
		return r, ok, err
	}, func(o tree.Object) error {
		if first < 0 {
			first = read
		}
		return nil
	})
	if err != nil || first < 0 || first >= len(rows) {
		t.Fatalf("first output after %d of %d occurrences: %v", first, len(rows), err)
	}
}

func TestStreamTermsCancellation(t *testing.T) {
	rows := occurrences(largeTerms(5000))
	for _, at := range []string{"source", "sink"} {
		t.Run(at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			next := occurrenceSource(rows)
			root, err := BuildTermsStream(ctx, "en", func() (TermOccurrence, bool, error) {
				row, ok, err := next()
				if at == "source" && !ok {
					cancel()
				}
				return row, ok, err
			}, func(tree.Object) error {
				if at == "sink" {
					cancel()
				}
				return nil
			})
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(root, format.Root{}) {
				t.Fatalf("root %+v, error %v", root, err)
			}
		})
	}
}

func TestStreamTermsFailures(t *testing.T) {
	rows := occurrences(largeTerms(600))
	sentinel := errors.New("test source or sink failure")
	bad := func(f func([]TermOccurrence)) []TermOccurrence {
		out := append([]TermOccurrence(nil), rows...)
		f(out)
		return out
	}
	cases := []struct {
		name    string
		profile string
		source  func() (TermOccurrence, bool, error)
		sink    func(tree.Object) error
		want    error
		code    format.Code
	}{
		{name: "profile", profile: "", source: occurrenceSource(rows), code: format.CodeInvalid},
		{name: "order", profile: "en", source: occurrenceSource(bad(func(r []TermOccurrence) { r[1], r[2] = r[2], r[1] })), code: format.CodeOrder},
		{name: "word count", profile: "en", source: occurrenceSource([]TermOccurrence{rows[0], {ID: rows[0].ID, WordCount: 3, Field: 0, Term: rows[0].Term}}), code: format.CodeInvalid},
		{name: "position", profile: "en", source: occurrenceSource(bad(func(r []TermOccurrence) { r[0].Term.Position = 2 })), code: format.CodeInvalidSpan},
		{name: "flags", profile: "en", source: occurrenceSource(bad(func(r []TermOccurrence) { r[0].Term.Origin = "bad" })), code: format.CodeInvalid},
		{name: "source", profile: "en", source: func() (TermOccurrence, bool, error) { return TermOccurrence{}, false, sentinel }, want: sentinel},
		{name: "sink", profile: "en", source: occurrenceSource(rows), sink: func(tree.Object) error { return sentinel }, want: sentinel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := tc.sink
			if sink == nil {
				sink = func(tree.Object) error { return nil }
			}
			root, err := BuildTermsStream(context.Background(), tc.profile, tc.source, sink)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || tc.code != "" && format.CodeOf(err) != tc.code || !reflect.DeepEqual(root, format.Root{}) {
				t.Fatalf("got root %+v and error %v", root, err)
			}
		})
	}
}
