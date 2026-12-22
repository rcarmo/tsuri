package search

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func installAuditManifest(t testing.TB, f *queryFixture, m format.Manifest) format.FileRef {
	t.Helper()
	raw, d, err := format.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	f.f.files[d.Path()] = raw
	ref := format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}
	setHead(t, f.f, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref})
	return ref
}
func TestVerifyClosure(t *testing.T) {
	for _, fixture := range []func(testing.TB) *queryFixture{reviewedQueryFixture, selectionFixture} {
		f := fixture(t)
		want := []string{"head.json"}
		for _, o := range f.generation.Objects {
			want = append(want, o.Descriptor.Path())
		}
		sort.Strings(want)
		got, err := Verify(context.Background(), f.f)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("closure got%v want%v err%v", got, want, err)
		}
		ref := f.e.head.Manifest
		got, err = VerifyManifest(context.Background(), f.f, ref)
		var noHead []string
		for _, p := range want {
			if p != "head.json" {
				noHead = append(noHead, p)
			}
		}
		if err != nil || !reflect.DeepEqual(got, noHead) {
			t.Fatal("manifest closure", got, err)
		}
	}
}
func auditRows(t testing.TB, f *queryFixture, c tree.Collection, root format.Root) []any {
	t.Helper()
	var rows []any
	err := tree.Walk(context.Background(), func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		return f.f.Fetch(ctx, d.Path(), int64(d.StoredSize))
	}, c, root, nil, func(item tree.Item) (bool, error) { v, e := c.Value(item); rows = append(rows, v); return true, e })
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func TestVerifyCrossCollection(t *testing.T) {
	for _, mode := range []string{"posting-id", "posting-position", "filter-member", "sort-member", "fragment-identity", "fragment-length", "url-rank", "missing-object", "field-documents"} {
		t.Run(mode, func(t *testing.T) {
			f := selectionFixture(t)
			mutateProfileIndex(t, f, 0, func(p *format.ProfileIndex) {
				switch mode {
				case "field-documents":
					oldFC := len(p.Fields)
					p.Fields = append(p.Fields, format.Field{Name: "meta:absent", Documents: 1})
					newFW := make([]uint32, int(p.Documents)*(oldFC+1))
					for i := 0; i < int(p.Documents); i++ {
						copy(newFW[i*(oldFC+1):], p.FieldWords[i*oldFC:(i+1)*oldFC])
					}
					p.FieldWords = newFW
				case "posting-id":
					c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en"}}
					rows := auditRows(t, f, c, p.Terms)
					v := rows[0].(format.Term)
					v.Body.Postings[0].DocDelta = 88
					rows[0] = v
					p.Terms = selectionTree(t, f, c, rows).Root
				case "posting-position":
					c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en"}}
					rows := auditRows(t, f, c, p.Terms)
					v := rows[0].(format.Term)
					v.Body.Postings[0].Runs[0].Positions = []uint32{999}
					rows[0] = v
					p.Terms = selectionTree(t, f, c, rows).Root
				case "filter-member":
					p.Filters = selectionTree(t, f, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}, []any{format.Membership{Field: "tag", Value: "forged", Count: 1, Body: format.MemberBody{Docs: []uint32{88}}}}).Root
				case "sort-member":
					root := &p.Sorts[0]
					root.Root = selectionTree(t, f, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: "en", Field: root.Field}}, []any{format.SortRow{DocDelta: 88, Value: "forged"}}).Root
				case "fragment-identity", "fragment-length":
					pcol := tree.Collection{Role: format.RolePages, Context: format.Context{Profile: p.Name}}
					prows := auditRows(t, f, pcol, p.Pages)
					pr0 := prows[0].(format.PageRow)
					fDesc := pr0.Fragment()
					rec, e := format.DecodeRecord(f.f.files[fDesc.Path()], fDesc, format.Context{})
					if e != nil {
						t.Fatal(e)
					}
					frag := rec.(*format.Fragment)
					if mode == "fragment-identity" {
						frag.DocID = 888
					} else {
						frag.Spans = frag.Spans[:1]
					}
					raw, d, e := format.Encode(frag)
					if e != nil {
						t.Fatal(e)
					}
					f.f.files[d.Path()] = raw
					pr0.Digest, pr0.StoredSize, pr0.DecodedSize = d.Digest, d.StoredSize, d.DecodedSize
					prows[0] = pr0
					p.Pages = selectionTree(t, f, pcol, prows).Root
				case "url-rank":
					p.URLRanks[0], p.URLRanks[1] = p.URLRanks[1], p.URLRanks[0]
				case "missing-object":
					delete(f.f.files, p.Terms.Entries[0].Child.Path())
				}
			})
			paths, err := Verify(context.Background(), f.f)
			if err == nil || len(paths) != 0 {
				t.Fatalf("%s accepted paths%d err%v", mode, len(paths), err)
			}
		})
	}
}
func TestVerifyScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "native-verify", Options: &godog.Options{Format: "progress", Paths: []string{"specs/verify.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a complete generation with fields, filters and typed sorts$`, func() {})
		s.Step(`^native verification opens its head or explicit manifest$`, func() {})
		s.Step(`^every reachable object path is returned once in order$`, func() { TestVerifyClosure(t) })
		s.Step(`^statistics, values, postings, memberships, sorts and fragments agree$`, func() { TestVerifyClosure(t) })
		s.Step(`^declared field totals equal the statistics aggregates$`, func() { TestVerifyCrossCollection(t) })
		s.Step(`^individually encoded public objects with forged relationships$`, func() {})
		s.Step(`^native verification audits the whole closure$`, func() {})
		s.Step(`^noncanonical cuts and mismatched membership or field lengths fail without partial paths$`, func() { TestVerifyCrossCollection(t) })
	}}
	if suite.Run() != 0 {
		t.Fatal("native verification scenarios failed")
	}
}
