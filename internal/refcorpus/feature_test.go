package refcorpus

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"github.com/cucumber/godog"
)

func TestReferenceCorpusFeature(t *testing.T) {
	var output bytes.Buffer
	var profile Profile
	var digests [2]string
	var streams [2][]Op
	var measured MetricsReport
	suite := godog.TestSuite{Name: "reference-corpus", Options: &godog.Options{Paths: []string{"../../specs/tooling/refcorpus.feature"}, Format: "progress", Strict: true, Output: &output, Randomize: 0, Concurrency: 1}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^the r65k profile sliced to (\d+) pages$`, func(n int) error { profile = R65k(); profile.Pages = n; _, err := New(profile); return err })
		s.Step(`^I generate the slice twice$`, func() error {
			for i := range digests {
				d, err := Digest(context.Background(), profile)
				if err != nil {
					return err
				}
				digests[i] = d
			}
			return nil
		})
		s.Step(`^both canonical digests equal the reviewed slice digest$`, func() error {
			if digests[0] != sliceDigest || digests[1] != sliceDigest {
				return fmt.Errorf("digests %v, expected %s", digests, sliceDigest)
			}
			return nil
		})
		s.Step(`^the first 100 pages of each language retain metadata filters and typed sorts$`, func() error {
			g, err := New(profile)
			if err != nil {
				return err
			}
			count := map[string]int{}
			for i := 0; count["en"] < 100 || count["pt"] < 100; i++ {
				if i >= profile.Pages {
					return fmt.Errorf("insufficient language sample: %v", count)
				}
				p, err := g.Page(i, Rev{})
				if err != nil {
					return err
				}
				if count[p.Lang] >= 100 {
					continue
				}
				ex, err := analysis.ExtractHTML(p.Key, []byte(p.HTML))
				if err != nil {
					return err
				}
				if ex.Language != p.Lang || ex.Fields == nil || len(ex.Fields.Meta) != 2 || len(ex.Fields.Filters) != 3 || len(ex.Fields.Sorts) != 2 || ex.Fields.Sorts["date"].Type != "number" || ex.Fields.Sorts["title"].Type != "string" {
					return fmt.Errorf("page %d has wrong extraction fields", i)
				}
				count[p.Lang]++
			}
			return nil
		})
		s.Step(`^I apply the same edits additions and removals twice$`, func() error {
			for i := range streams {
				streams[i] = nil
				m, err := NewMutator(profile, 9)
				if err != nil {
					return err
				}
				for j := range 200 {
					op, err := m.Apply([]string{"body", "meta", "tag", "add", "remove"}[j%5])
					if err != nil {
						return err
					}
					streams[i] = append(streams[i], op)
				}
			}
			return nil
		})
		s.Step(`^both mutation streams are identical$`, func() error {
			if !reflect.DeepEqual(streams[0], streams[1]) {
				return fmt.Errorf("mutation streams differ")
			}
			return nil
		})
		s.Step(`^removed page indices are never reused$`, func() error {
			dead := map[int]bool{}
			for _, op := range streams[0] {
				if dead[op.Index] {
					return fmt.Errorf("removed index %d reused", op.Index)
				}
				if op.Kind == "remove" {
					dead[op.Index] = true
				}
			}
			return nil
		})
		s.Step(`^a synthetic CLI with recorded output and a work directory$`, func() error { return nil })
		s.Step(`^I measure an initial build an edit and a no-op$`, func() error { var err error; measured, err = helperMeasure(t, false); return err })
		s.Step(`^every preparation names the same public output as its publication$`, func() error { return measureOutputBindings(measured) })
		s.Step(`^the report contains command timings and changed object bytes$`, func() error {
			if len(measured.Operations) != 3 {
				return fmt.Errorf("missing operation metrics")
			}
			for i, op := range measured.Operations {
				expected := 2
				if i == 2 {
					expected = 1
				}
				if len(op.Commands) != expected || op.Commands[0].WallMS <= 0 {
					return fmt.Errorf("missing timing")
				}
				if i == 0 && (!op.HeadChanged || op.AddedObjects != 2 || op.AddedBytes <= 8) || i == 1 && (!op.HeadChanged || op.AddedObjects != 1 || op.AddedBytes != 8) {
					return fmt.Errorf("wrong edit metrics")
				}
				if i == 2 && (op.HeadChanged || op.AddedObjects != 0) {
					return fmt.Errorf("no-op published changes")
				}
			}
			return nil
		})
		s.Step(`^untraced queries have null request counts$`, func() error {
			if len(measured.Queries) < 6 {
				return fmt.Errorf("missing queries")
			}
			for _, q := range measured.Queries {
				if q.Requests != nil || q.Bytes != nil {
					return fmt.Errorf("invented trace")
				}
			}
			return nil
		})
	}}
	if status := suite.Run(); status != 0 {
		t.Fatalf("tooling scenarios failed (%d):\n%s", status, output.String())
	}
}
