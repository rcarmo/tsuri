package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func TestVerifyChunkedClosure(t *testing.T) {
	docs := make([]index.Document, 4200)
	for i := range docs {
		docs[i] = queryDocument(t, uint32(i), "red red blue", "red", nil)
		docs[i].URL += "/" + strings.Repeat("x", 200)
		docs[i].Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"common"}}, Sorts: map[string]analysis.SortValue{"number": {Type: "number", Value: fmt.Sprint(i)}}}
	}
	f := queryFixtureFor(t, docs, nil)
	want := []string{"head.json"}
	kinds := map[format.Kind]bool{}
	for _, o := range f.generation.Objects {
		want = append(want, o.Descriptor.Path())
		kinds[o.Descriptor.Kind] = true
	}
	sort.Strings(want)
	if !kinds[format.KindPostingChunk] || !kinds[format.KindMemberChunk] || !kinds[format.KindNode] {
		t.Fatal("fixture not chunked")
	}
	got, err := Verify(context.Background(), f.f)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("chunked closure paths%d/%d %v", len(got), len(want), err)
	}
	// A previously successful audit cannot mask missing dependencies on retry.
	for _, kind := range []format.Kind{format.KindPostingChunk, format.KindMemberChunk, format.KindNode} {
		for _, o := range f.generation.Objects {
			if o.Descriptor.Kind != kind {
				continue
			}
			delete(f.f.files, o.Descriptor.Path())
			got, err = Verify(context.Background(), f.f)
			f.f.files[o.Descriptor.Path()] = o.Stored
			if err == nil || len(got) != 0 {
				t.Fatal("missing chunk accepted", kind, err)
			}
			break
		}
	}
}
func TestVerifyAssetsAndEmptyGeneration(t *testing.T) {
	f := queryFixtureFor(t, nil, nil)
	raw := []byte("asset data")
	m := f.generation.Manifest
	m.Assets = []format.Asset{{Path: "client/test.js", Size: uint32(len(raw)), Digest: format.Digest(fmt.Sprintf("%x", sha256.Sum256(raw)))}}
	ref := installAuditManifest(t, f, m)
	f.f.files[m.Assets[0].Path] = raw
	paths, err := VerifyManifest(context.Background(), f.f, ref)
	want := []string{"client/test.js", ref.Path}
	sort.Strings(want)
	if err != nil || !reflect.DeepEqual(paths, want) {
		t.Fatal("empty assets", paths, err)
	}
	for _, mode := range []string{"digest", "size", "missing"} {
		switch mode {
		case "digest":
			f.f.files[m.Assets[0].Path] = []byte("wrong data")
		case "size":
			f.f.files[m.Assets[0].Path] = append(raw, '!')
		case "missing":
			delete(f.f.files, m.Assets[0].Path)
		}
		paths, err = VerifyManifest(context.Background(), f.f, ref)
		if err == nil || len(paths) != 0 {
			t.Fatal("invalid asset accepted", mode, err)
		}
	}
}
func TestVerifyCancellationAndRetry(t *testing.T) {
	f := selectionFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	f.f.callback = func(string) {
		calls++
		if calls == 4 {
			cancel()
		}
	}
	paths, err := Verify(ctx, f.f)
	if !errors.Is(err, context.Canceled) || len(paths) != 0 {
		t.Fatal("cancelled audit returned paths", paths, err)
	}
	f.f.callback = nil
	if _, err = Verify(context.Background(), f.f); err != nil {
		t.Fatal("retry failed", err)
	}
}
func TestVerifyInlineBoundaries(t *testing.T) {
	for _, role := range []string{"postings", "members"} {
		f := selectionFixture(t)
		m := f.generation.Manifest
		p := &m.Profiles[0]
		if role == "members" {
			root := selectionTree(t, f, tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: "en", Field: "tag", Value: "tiny"}}, []any{uint32(0)}).Root
			p.Filters = selectionTree(t, f, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}, []any{format.Membership{Field: "tag", Value: "tiny", Count: 1, Body: format.MemberBody{Chunked: true, Root: root}}}).Root
		} else {
			c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en", Field: "body"}}
			rows := auditRows(t, f, c, p.Fields[0].Terms)
			term := rows[0].(format.Term)
			postings := make([]any, len(term.Body.Postings))
			var id uint32
			for i, row := range term.Body.Postings {
				id += row.DocDelta
				row.DocDelta = id
				postings[i] = row
			}
			root := selectionTree(t, f, tree.Collection{Role: format.RolePostings, Context: format.Context{Profile: "en", Field: "body", Key: term.Key}}, postings).Root
			term.Body = format.PostingBody{Chunked: true, Root: root}
			rows[0] = term
			p.Fields[0].Terms = selectionTree(t, f, c, rows).Root
		}
		installAuditManifest(t, f, m)
		paths, err := Verify(context.Background(), f.f)
		if err == nil || len(paths) != 0 {
			t.Fatal("noncanonical inline choice accepted", role, err)
		}
	}
}
func TestVerifyProfileUniqueness(t *testing.T) {
	for _, mode := range []string{"id", "url", "sort-type"} {
		a := queryDocument(t, 0, "red", "", nil)
		b := queryDocument(t, 7, "blue", "", nil)
		b.Extraction, _ = analysis.ExtractText("blue", "pt", 24)
		a.Extraction.Fields = &analysis.Fields{Sorts: map[string]analysis.SortValue{"number": {Type: "number", Value: "1"}}}
		b.Extraction.Fields = &analysis.Fields{Sorts: map[string]analysis.SortValue{"number": {Type: "number", Value: "2"}}}
		f := queryFixtureFor(t, []index.Document{a, b}, nil)
		m := f.generation.Manifest
		p := &m.Profiles[1]
		switch mode {
		case "id": // Move a profile's valid statistic/value IDs into another profile.
			c := tree.Collection{Role: format.RoleStats, FieldCount: 2, Context: format.Context{Profile: p.Name}}
			rows := auditRows(t, f, c, p.Stats)
			v := rows[0].(format.StatRow)
			v.DocDelta = 0
			rows[0] = v
			p.Stats = selectionTree(t, f, c, rows).Root
		case "url":
			c := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: p.Name}}
			rows := auditRows(t, f, c, p.Values)
			v := rows[0].(format.ValueRow)
			v.URL = "/0"
			rows[0] = v
			p.Values = selectionTree(t, f, c, rows).Root
		case "sort-type":
			p.Sorts[0].Type = 1
			p.Sorts[0].Root = selectionTree(t, f, tree.Collection{Role: format.RoleSorts, SortType: 1, Context: format.Context{Profile: p.Name, Field: "number"}}, []any{format.SortRow{DocDelta: 7, Value: "text"}}).Root
		}
		installAuditManifest(t, f, m)
		paths, err := Verify(context.Background(), f.f)
		if err == nil || len(paths) != 0 {
			t.Fatal("cross-profile conflict accepted", mode, err)
		}
	}
}
func FuzzVerifyGeneration(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 12 {
			raw = raw[:12]
		}
		docs := make([]index.Document, len(raw))
		for i, b := range raw {
			docs[i] = queryDocument(t, uint32(i)*100000000, "red blue", fmt.Sprintf("title %d", b), nil)
			docs[i].Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {fmt.Sprint(b % 3)}}}
		}
		fixture := queryFixtureFor(t, docs, nil)
		paths, err := Verify(context.Background(), fixture.f)
		if err != nil || len(paths) != len(fixture.generation.Objects)+1 {
			t.Fatal("valid fuzz closure", err)
		}
		if len(docs) > 0 {
			for _, o := range fixture.generation.Objects {
				if o.Descriptor.Kind != format.KindFragment {
					continue
				}
				delete(fixture.f.files, o.Descriptor.Path())
				paths, err = Verify(context.Background(), fixture.f)
				if err == nil || len(paths) != 0 {
					t.Fatal("missing fuzz fragment accepted")
				}
				break
			}
		}
	})
}
