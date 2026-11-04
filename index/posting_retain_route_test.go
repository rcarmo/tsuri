package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestRetainedPostingRoutes(t *testing.T) {
	for _, count := range []int{3, 512} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			ctx := context.Background()
			docs := make([]FieldDocument, count)
			for i := range docs {
				_, a, err := analysis.AnalyseText("heron heron", "en", 24)
				if err != nil {
					t.Fatal(err)
				}
				docs[i] = FieldDocument{ID: uint32(i), Analysis: a}
			}
			parent, err := BuildTerms(ctx, "en", "body", docs)
			if err != nil {
				t.Fatal(err)
			}
			old, err := LookupTerm(ctx, fetchObjects(parent), "en", "body", parent.Root, "heron")
			if err != nil {
				t.Fatal(err)
			}
			if old.Body.Chunked != (count == 512) {
				t.Fatalf("A-SC029-058 vacuous route chunked%v count%d", old.Body.Chunked, count)
			}
			assembled := 0
			observed := ObservePostings(ctx, func(profile, field string, id uint32) {
				if profile != "en" || field != "body" || id != 0 {
					t.Errorf("A-SC029-058 wrong assembly context%s/%s/%d", profile, field, id)
				}
				assembled++
			})
			changes := []FieldChange{{ID: 0, Before: []string{"heron"}, After: &docs[0].Analysis}}
			result, err := EditTerms(observed, fetchObjects(parent), "en", "body", parent.Root, changes)
			if err != nil {
				t.Fatal(err)
			}
			if assembled != 0 || !reflect.DeepEqual(result.Root, parent.Root) || len(result.Objects) != 0 || len(result.Replaced) != 0 {
				t.Fatalf("A-SC029-058 unchanged route assembled%d/delta%+v", assembled, result)
			}
			next := docs[0].Analysis
			next.Terms = slices.Clone(next.Terms)
			next.Terms[1].Weight = 48
			changes[0].After = &next
			result, err = EditTerms(observed, fetchObjects(parent), "en", "body", parent.Root, changes)
			if err != nil {
				t.Fatal(err)
			}
			if assembled != 1 {
				t.Fatalf("A-SC029-058 changed posting calls%d;want1", assembled)
			}
			final := slices.Clone(docs)
			final[0].Analysis = next
			requireTermsDelta(t, parent, final, result)
		})
	}
}

func LookupTerm(ctx context.Context, fetch tree.Fetch, profile, field string, root format.Root, key string) (format.Term, error) {
	c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field}}
	item, ok, err := tree.Lookup(ctx, fetch, c, root, format.TextKey(key))
	if err != nil {
		return format.Term{}, err
	}
	if !ok {
		return format.Term{}, fmt.Errorf("term absent")
	}
	v, err := c.Value(item)
	if err != nil {
		return format.Term{}, err
	}
	return v.(format.Term), nil
}

func TestRetainedPostingCanonicalVariants(t *testing.T) {
	_, a, err := analysis.AnalyseText("heron heron", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	group := &termDocument{words: a.WordCount, terms: a.Terms}
	p, err := assemblePosting(0, group)
	if err != nil {
		t.Fatal(err)
	}
	if !postingMatches(0, p, group) {
		t.Fatal("A-SC029-058 canonical positions rejected")
	}
	p.Runs[0].Positions[1] = 0
	if postingMatches(0, p, group) {
		t.Fatal("A-SC029-058 missing canonical position accepted")
	}
}
