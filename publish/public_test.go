package publish

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func provePublic(t testing.TB, s *state.Store, p *build.Plan) publicProof {
	t.Helper()
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	private, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := checkPublic(context.Background(), s.Fetch, p, e, private)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}
func TestPublicValidTransitions(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s, p, a, o := preparedEnvelope(t)
	provePublic(t, s, p)
	fixtureCommit(t, s, p)
	o.Client = nil
	b := a
	b.SourceKey = "b"
	b.URL = "/b"
	for step := 0; step < 7; step++ {
		changes := build.ChangeSet{}
		switch step {
		case 0:
			a.Title = "changed"
			changes.Changes = []build.Change{{Upsert: &a}, {Upsert: &b}}
		case 1:
			a.Extraction.Fields = &analysis.Fields{Meta: map[string]string{"description": "summary"}, Filters: map[string][]string{"tag": {"red", "blue"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "3"}}}
			changes.Changes = []build.Change{{Upsert: &a}}
		case 2:
			o.Config.Metadata = []string{"description"}
			changes = build.ChangeSet{Complete: true, Changes: []build.Change{{Upsert: &a}, {Upsert: &b}}}
		case 3:
			text, err := analysis.ExtractText("ola mundo", "pt", 24)
			if err != nil {
				t.Fatal(err)
			}
			b.Extraction = text
			changes.Changes = []build.Change{{Upsert: &b}}
		case 4:
			changes.Changes = []build.Change{{Upsert: &b}}
		case 5:
			changes.Changes = []build.Change{{Remove: "a"}}
		case 6:
			changes = build.ChangeSet{Complete: true}
		}
		p = nextPrivate(t, s, changes, o)
		t.Run(fmt.Sprint(step), func(t *testing.T) { provePublic(t, s, p) })
		if !p.Unchanged {
			fixtureCommit(t, s, p)
		}
	}
}
func resealPublicManifest(t testing.TB, p *build.Plan) {
	t.Helper()
	raw, d, err := format.Encode(p.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range p.Public {
		if o.Descriptor.Kind == format.KindManifest {
			p.Public[i] = tree.Object{Descriptor: d, Stored: raw}
		}
	}
	p.ManifestObject = tree.Object{Descriptor: d, Stored: raw}
	p.Pointer.Manifest = d
	head, err := format.DecodeHead(p.Head)
	if err != nil {
		t.Fatal(err)
	}
	head.Manifest.Path = d.Path()
	head.Manifest.Digest = d.Digest
	head.Manifest.Size = d.StoredSize
	p.Head, err = format.EncodeHead(*head)
	if err != nil {
		t.Fatal(err)
	}
	p.Pointer.HeadTag = hash(p.Head)
}
func TestPublicRejectsCanonicalForgeries(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"values-row", "reused-child", "manifest-total", "stale-terms"} {
		t.Run(mode, func(t *testing.T) {
			s, p, doc, o := preparedEnvelope(t)
			fixtureCommit(t, s, p)
			o.Client = nil
			doc.Title = "changed title"
			p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
			profile := &p.Manifest.Profiles[0]
			switch mode {
			case "values-row":
				old := profile.Values.Entries[0].Child
				found := false
				for i, obj := range p.Public {
					if obj.Descriptor == old {
						record, err := format.DecodeRecord(obj.Stored, old, format.Context{})
						if err != nil {
							t.Fatal(err)
						}
						record.(*format.ValuesLeaf).Rows[0].URL = "/counterfeit"
						raw, d, err := format.Encode(record)
						if err != nil {
							t.Fatal(err)
						}
						p.Public[i] = tree.Object{Descriptor: d, Stored: raw}
						profile.Values.Entries[0].Child = d
						found = true
						break
					}
				}
				if !found {
					t.Fatal("new values leaf absent")
				}
			case "reused-child":
				profile.Values = p.ParentManifest.Profiles[0].Values
			case "manifest-total":
				profile.Fields[0].TotalWords++
				profile.Stats.Entries[0].Aggregate[1]++
			case "stale-terms":
				profile.Terms = p.ParentManifest.Profiles[0].Terms
			}
			resealPublicManifest(t, p)
			e, err := checkEnvelope(context.Background(), s, p)
			if err != nil {
				t.Fatal("forgery failed envelope", err)
			}
			private, err := checkPrivate(context.Background(), s.Fetch, p, e)
			if err != nil {
				t.Fatal("forgery failed private transition", err)
			}
			if _, err = checkPublic(context.Background(), s.Fetch, p, e, private); state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatal("canonical public forgery accepted", err)
			}
		})
	}
}
func TestPublicSparseBound(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s, p, doc, o := preparedEnvelope(t)
	docs := make([]build.Document, 512)
	changes := build.ChangeSet{Complete: true}
	for i := range docs {
		docs[i] = doc
		docs[i].SourceKey = fmt.Sprintf("key-%04d", i)
		docs[i].URL = fmt.Sprintf("/doc-%04d", i)
		changes.Changes = append(changes.Changes, build.Change{Upsert: &docs[i]})
	}
	p = nextPrivate(t, s, changes, o)
	fixtureCommit(t, s, p)
	o.Client = nil
	docs[256].Title = "changed"
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[256]}}}, o)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	private, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	reads, fragments := 0, 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		reads++
		if d.Kind == format.KindFragment {
			fragments++
		}
		return s.Fetch(ctx, d)
	}
	public, err := checkPublic(context.Background(), fetch, p, e, private)
	if err != nil {
		t.Fatal(err)
	}
	publicReads := reads
	if err = checkDelta(context.Background(), fetch, p, e, private, public); err != nil {
		t.Fatal(err)
	}
	if reads >= 200 || fragments != 0 {
		t.Fatalf("unbounded public proof: reads=%d fragments=%d", reads, fragments)
	}
	t.Logf("512-holder public proof: fetches=%d; public+global/interval fetches=%d fragments=%d", publicReads, reads, fragments)
}
func TestPublicTransitionScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	done := func() error {
		if !verified {
			return fmt.Errorf("public assertion not executed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "public-transitions", Options: &godog.Options{Format: "progress", Paths: []string{"specs/public.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		for _, pattern := range []string{`^initial incremental and complete public transitions$`, `^an envelope and private transition that pass verification$`, `^a published public corpus with one changed holder$`} {
			s.Step(pattern, func() error { verified = false; return nil })
		}
		for _, step := range []struct {
			pattern, name string
			test          func(*testing.T)
		}{{`^their public collections are independently derived$`, "valid", TestPublicValidTransitions}, {`^a values row reused child or manifest total is forged$`, "forged", TestPublicRejectsCanonicalForgeries}, {`^its public collections are independently derived$`, "bounded", TestPublicSparseBound}} {
			s.Step(step.pattern, func() error { verified = t.Run(step.name, step.test); return done() })
		}
		for _, pattern := range []string{`^valid profiles and totals match their candidate manifests$`, `^public transition verification rejects the candidate$`, `^unchanged holders and stored fragments are not scanned$`} {
			s.Step(pattern, done)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("public transition scenarios failed")
	}
}
