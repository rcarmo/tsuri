package publish

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func TestCheckPlanValid(t *testing.T) {
	s, p, a, o := preparedEnvelope(t)
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	fixtureCommit(t, s, p)
	o.Client = nil
	for step := 0; step < 6; step++ {
		input := build.ChangeSet{Changes: []build.Change{{Upsert: &a}}}
		switch step {
		case 0:
			a.Title = "different"
		case 1:
		case 2:
			a.SourceKey = "/a"
			a.URL = "/a"
			input.Changes = []build.Change{{Remove: "a"}, {Upsert: &a}}
		case 3:
			input.Changes = []build.Change{{Remove: "/a"}}
		case 4:
			input.Changes = []build.Change{{Upsert: &a}}
		case 5:
			input.Complete = true
			o.Config.Metadata = []string{"description"}
		}
		p = nextPrivate(t, s, input, o)
		before := objectFiles(t, s)
		if err := CheckPlan(context.Background(), s, p); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if !reflect.DeepEqual(before, objectFiles(t, s)) {
			t.Fatal("CheckPlan wrote source")
		}
		if !p.Unchanged {
			fixtureCommit(t, s, p)
		}
	}
}
func TestCheckPlanRejectsDeltaForgeries(t *testing.T) {
	for _, mode := range []string{"extra-object", "missing-public", "missing-private", "release-erased", "interval-root"} {
		t.Run(mode, func(t *testing.T) {
			s, p, doc, o := preparedEnvelope(t)
			fixtureCommit(t, s, p)
			o.Client = nil
			doc.Title = "changed"
			p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
			switch mode {
			case "extra-object":
				old := p.Parent.Pointer.Docs.Native().Entries[0].Child
				raw, err := s.Fetch(context.Background(), old)
				if err != nil {
					t.Fatal(err)
				}
				p.Private = append(p.Private, tree.Object{Descriptor: old, Stored: raw})
				for i, d := range p.Released {
					if d == old {
						p.Released = append(p.Released[:i], p.Released[i+1:]...)
						break
					}
				}
			case "missing-public":
				for i, o := range p.Public {
					if o.Descriptor.Kind != format.KindManifest {
						p.Public = append(p.Public[:i], p.Public[i+1:]...)
						break
					}
				}
			case "missing-private":
				p.Private = p.Private[1:]
			case "release-erased":
				p.Released = nil
			case "interval-root":
				p.Pointer.Intervals = p.Parent.Pointer.Intervals
			}
			e, err := checkEnvelope(context.Background(), s, p)
			if err != nil {
				t.Fatal("forgery failed envelope", err)
			}
			private, err := checkPrivate(context.Background(), s.Fetch, p, e)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = checkPublic(context.Background(), s.Fetch, p, e, private); err != nil {
				t.Fatal(err)
			}
			if err = CheckPlan(context.Background(), s, p); state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatal("forged delta accepted", err)
			}
		})
	}
}
func TestCheckPlanScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	done := func() error {
		if !verified {
			return errors.New("check assertion not executed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "plan-check", Options: &godog.Options{Format: "progress", Paths: []string{"specs/check.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		for _, pattern := range []string{`^valid shared private roots and changed public collections$`, `^an envelope and contextual roots that pass verification$`} {
			s.Step(pattern, func() error { verified = false; return nil })
		}
		s.Step(`^the complete plan is independently verified$`, func() error { verified = t.Run("valid", TestCheckPlanValid); return done() })
		s.Step(`^objects releases or interval bookkeeping are forged$`, func() error { verified = t.Run("forged", TestCheckPlanRejectsDeltaForgeries); return done() })
		s.Step(`^its additions releases and intervals match without mutation$`, done)
		s.Step(`^the complete plan is rejected before publication$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("check scenarios failed")
	}
}

func TestCheckPlanSharedPrivateClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s, _, doc, o := preparedEnvelope(t)
	docs := make([]build.Document, 256)
	changes := build.ChangeSet{Complete: true}
	for i := range docs {
		docs[i] = doc
		docs[i].SourceKey = fmt.Sprintf("/page-%04d", i)
		docs[i].URL = docs[i].SourceKey
		changes.Changes = append(changes.Changes, build.Change{Upsert: &docs[i]})
	}
	p := nextPrivate(t, s, changes, o)
	if !sameJSON(p.Pointer.Keys, p.Pointer.URLs) {
		t.Fatal("fixture roots do not share closure")
	}
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	fixtureCommit(t, s, p)
	o.Client = nil
	docs[128].URL = "/moved"
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[128]}}}, o)
	if sameJSON(p.Pointer.Keys, p.Pointer.URLs) {
		t.Fatal("fixture did not split shared roots")
	}
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	for _, entry := range p.Parent.Pointer.Keys.Native().Entries {
		for _, released := range p.Released {
			if released == entry.Child {
				t.Fatal("still-live source-key object released")
			}
		}
	}
}
func TestCheckPlanEmptyAssetsAndDryRun(t *testing.T) {
	s, _, doc, o := preparedEnvelope(t)
	p := nextPrivate(t, s, build.ChangeSet{Complete: true}, o)
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	fixtureCommit(t, s, p)
	o.Client = nil
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	fixtureCommit(t, s, p)
	o.Client = &build.ClientBundle{}
	p = nextPrivate(t, s, build.ChangeSet{}, o)
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal("client-only library transition", err)
	}
	fixtureCommit(t, s, p)
	o.Client = nil
	o.DryRun = true
	o.ScratchDir = filepath.Join(t.TempDir(), "scratch")
	doc.Title = "dry"
	p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, o)
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal("dry plan", err)
	}
}
func TestCheckPlanInputAndSnapshotFailures(t *testing.T) {
	if err := CheckPlan(context.Background(), nil, nil); state.CodeOf(err) != state.CodeInvalidPlan {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CheckPlan(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s, p, _, _ := preparedEnvelope(t)
	fixtureCommit(t, s, p)
	if err := CheckPlan(context.Background(), s, p); state.CodeOf(err) != state.CodeConflict {
		t.Fatal("stale snapshot not rejected as conflict", err)
	}
}

func TestCheckPlanReportsInvalidAnalysis(t *testing.T) {
	s, p, _, _ := preparedEnvelope(t)
	p.Changes.Changes[0].Upsert.Extraction.Tokens[0].End = ^uint32(0)
	if err := CheckPlan(context.Background(), s, p); state.CodeOf(err) != state.CodeInvalidPlan {
		t.Fatal("malformed analysis did not return invalid_plan", err)
	}
}
