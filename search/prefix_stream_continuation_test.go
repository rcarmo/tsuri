package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// prefixTerms exceeds one 64 KiB term leaf with 1.5 KiB keys.
const prefixTerms = 200

func streamPrefixFixture(t testing.TB) (*matchFixture, []string) {
	t.Helper()
	f, _, _ := fixture(t)
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}
	var items []tree.Item
	for i := range prefixTerms {
		key := fmt.Sprintf("prefix%03d", i) + strings.Repeat("x", 1500)
		rows := []format.Posting{
			{DocDelta: 7, WordCount: prefixTerms, Surfaces: []string{"prefix000"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}},
			{DocDelta: ^uint32(0) - 7, WordCount: prefixTerms, Surfaces: []string{"prefix000"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}},
		}
		item, err := collection.Item(format.Term{Key: key, Field: "body", DF: 2, Body: format.PostingBody{Postings: rows}})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	built, err := tree.Build(context.Background(), collection, items)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{}
	var walk func([]format.Entry)
	walk = func(entries []format.Entry) {
		for _, entry := range entries {
			var record format.Record
			for _, object := range built.Objects {
				if object.Descriptor.Digest == entry.Child.Digest {
					f.files[entry.Child.Path()] = object.Stored
					record, err = format.DecodeRecord(object.Stored, entry.Child, collection.Context)
					if err != nil {
						t.Fatal(err)
					}
					break
				}
			}
			paths = append(paths, entry.Child.Path())
			if node, ok := record.(*format.Node); ok {
				walk(node.Entries)
			} else if _, ok := record.(*format.TermLeaf); !ok {
				t.Fatalf("not a canonical term route: %T", record)
			}
		}
	}
	walk(built.Root.Entries)
	leaves := 0
	for _, object := range built.Objects {
		if object.Descriptor.Kind == format.KindTermLeaf {
			leaves++
		}
	}
	if leaves < 2 || len(paths) < 2 {
		t.Fatal("prefix fixture must cross canonical term leaves")
	}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	e.options.CacheBytes = -1
	f.requests = nil
	return &matchFixture{e: e, f: f, profile: "en", field: testField{Field: format.Field{Name: "body", Documents: 2, TotalWords: 2 * prefixTerms}, Terms: built.Root}}, paths
}

func TestPrefixStreamConsumption(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, staged := range []bool{false, true} {
		for _, corrupt := range []bool{false, true} {
			t.Run(fmt.Sprintf("staged-%v-corrupt-%v", staged, corrupt), func(t *testing.T) {
				f, paths := streamPrefixFixture(t)
				last := paths[len(paths)-1]
				if corrupt {
					raw := append([]byte(nil), f.f.files[last]...)
					raw[len(raw)-1] ^= 1
					f.f.files[last] = raw
				}
				q := f.e.beginRequest()
				words := map[uint32]uint32{}
				c, err := matcherFor(context.Background(), q, "en", f.field, matchClause{prefix: "prefix", words: []analysis.QueryWord{matchWord("prefix")}}, &words)
				if err != nil {
					t.Fatal(err)
				}
				units, err := driveField(t, c, staged)
				gotPaths := []string{}
				for _, request := range f.f.requests {
					gotPaths = append(gotPaths, request.Path)
				}
				if !reflect.DeepEqual(gotPaths, paths) {
					t.Fatalf("A-SC026-010: paths=%v want=%v", gotPaths, paths)
				}
				if corrupt {
					var typed *Error
					if !errors.As(err, &typed) || typed.Code != format.CodeDigest || typed.Path != last || units != nil || len(words) != 2 || len(q.seen) != 0 || q.live {
						t.Fatalf("A-SC026-010: late failure=%v units=%v words=%v", err, units, words)
					}
				} else {
					if err != nil || len(units) != 1 || !reflect.DeepEqual(words, map[uint32]uint32{7: prefixTerms, ^uint32(0): prefixTerms}) {
						t.Fatalf("A-SC026-010: prefix=%v words=%v", err, words)
					}
					want := map[uint32][]occurrence{}
					for _, id := range []uint32{7, ^uint32(0)} {
						for position := range uint32(prefixTerms) {
							want[id] = append(want[id], expected(position, 16, false))
						}
					}
					wantOccurrences(t, units[0], want)
					if err := q.finish(context.Background()); err != nil {
						t.Fatal(err)
					}
				}
				if c.terms != nil || c.postings != nil || c.leaf != nil || c.current != nil || c.words != nil || c.units != nil || c.jobs != nil || c.need != nil || len(q.routes) != 0 || len(q.matchers) != 0 || f.e.CacheStats().PendingObjects != 0 || f.e.CacheStats().ResidentObjects != 0 {
					t.Fatal("A-SC026-010: streamed prefix retained decoded or pending objects")
				}
			})
		}
	}
}
