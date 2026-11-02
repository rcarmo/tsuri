package search

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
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
	for _, mode := range []string{"stats-id", "posting-length", "filter-member", "sort-member", "fragment-identity", "fragment-length", "missing-object", "noncanonical-values", "field-documents", "field-words"} {
		t.Run(mode, func(t *testing.T) {
			f := selectionFixture(t)
			m := f.generation.Manifest
			p := &m.Profiles[0]
			switch mode {
			case "field-documents":
				c := tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(p.Fields)), Context: format.Context{Profile: "en"}}
				rows := auditRows(t, f, c, p.Stats)
				p.Fields = append(p.Fields, format.Field{Name: "meta:absent", Documents: 1, Terms: format.Root{Role: format.RoleTerms, Entries: []format.Entry{}}})
				c.FieldCount++
				p.Stats = selectionTree(t, f, c, rows).Root
			case "field-words":
				p.Fields[0].TotalWords++
			case "stats-id":
				c := tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(p.Fields)), Context: format.Context{Profile: "en"}}
				rows := auditRows(t, f, c, p.Stats)
				v := rows[1].(format.StatRow)
				v.DocDelta = 8
				rows[1] = v
				p.Stats = selectionTree(t, f, c, rows).Root
			case "posting-length":
				c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en", Field: "body"}}
				rows := auditRows(t, f, c, p.Fields[0].Terms)
				v := rows[0].(format.Term)
				if v.Body.Chunked {
					t.Fatal("expected inline fixture")
				}
				v.Body.Postings[0].WordCount++
				rows[0] = v
				p.Fields[0].Terms = selectionTree(t, f, c, rows).Root
			case "filter-member":
				p.Filters = selectionTree(t, f, tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}, []any{format.Membership{Field: "tag", Value: "forged", Count: 1, Body: format.MemberBody{Docs: []uint32{88}}}}).Root
			case "sort-member":
				root := &p.Sorts[0]
				root.Root = selectionTree(t, f, tree.Collection{Role: format.RoleSorts, SortType: root.Type, Context: format.Context{Profile: "en", Field: root.Field}}, []any{format.SortRow{DocDelta: 88, Value: "forged"}}).Root
			case "fragment-identity", "fragment-length":
				c := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: "en"}}
				rows := auditRows(t, f, c, p.Values)
				v := rows[0].(format.ValueRow)
				rec, e := format.DecodeRecord(f.f.files[v.Fragment.Path()], v.Fragment, format.Context{})
				if e != nil {
					t.Fatal(e)
				}
				frag := rec.(*format.Fragment)
				if mode == "fragment-identity" {
					frag.URL = "/forged"
				} else {
					frag.Spans = frag.Spans[:1]
				}
				raw, d, e := format.Encode(frag)
				if e != nil {
					t.Fatal(e)
				}
				f.f.files[d.Path()] = raw
				v.Fragment = d
				rows[0] = v
				p.Values = selectionTree(t, f, c, rows).Root
			case "noncanonical-values":
				c := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: "en"}}
				rows := auditRows(t, f, c, p.Values)
				var entries []format.Entry
				for _, part := range [][]any{rows[:2], rows[2:]} {
					leaf := format.ValuesLeaf{Profile: "en"}
					var previous uint32
					for i, v := range part {
						row := v.(format.ValueRow)
						id := row.DocDelta
						if i > 0 {
							row.DocDelta -= previous
						}
						previous = id
						leaf.Rows = append(leaf.Rows, row)
					}
					raw, d, e := format.Encode(leaf)
					if e != nil {
						t.Fatal(e)
					}
					f.f.files[d.Path()] = raw
					entries = append(entries, format.Entry{Low: format.IDKey(part[0].(format.ValueRow).DocDelta), High: format.IDKey(part[len(part)-1].(format.ValueRow).DocDelta), Count: uint32(len(part)), Child: d})
				}
				p.Values = format.Root{Role: format.RoleValues, Level: 1, Entries: entries}
			case "missing-object":
				delete(f.f.files, p.Fields[0].Terms.Entries[0].Child.Path())
			}
			installAuditManifest(t, f, m)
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
