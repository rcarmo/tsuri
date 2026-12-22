package publish

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func provePrivate(t testing.TB, s *state.Store, p *build.Plan) privateProof {
	t.Helper()
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}
func nextPrivate(t testing.TB, s *state.Store, changes build.ChangeSet, o build.Options) *build.Plan {
	t.Helper()
	p, err := build.Prepare(context.Background(), s, changes, o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestPrivateValidTransitions(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"initial", "update", "addition", "removal", "unknown-removal", "unchanged", "complete-omission", "complete-unchanged", "config", "restoration", "url-swap"} {
		t.Run(mode, func(t *testing.T) {
			s, p, doc, o := preparedEnvelope(t)
			if mode != "initial" {
				fixtureCommit(t, s, p)
				o.Client = nil
				changes := build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}
				switch mode {
				case "update":
					doc.Title = "updated"
				case "addition":
					b := doc
					b.SourceKey = "b"
					b.URL = "/b"
					changes.Changes = append(changes.Changes, build.Change{Upsert: &b})
				case "removal":
					changes.Changes = []build.Change{{Remove: "a"}}
				case "unknown-removal":
					changes.Changes = []build.Change{{Remove: "absent"}}
				case "complete-omission":
					changes = build.ChangeSet{Complete: true}
				case "complete-unchanged":
					changes.Complete = true
				case "config":
					changes.Complete = true
					o.Config.Metadata = []string{"description"}
				case "restoration":
					p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Remove: "a"}}}, o)
					fixtureCommit(t, s, p)
					b := doc
					b.SourceKey = "b"
					b.URL = "/b"
					changes.Changes = append(changes.Changes, build.Change{Upsert: &b})
				case "url-swap":
					b := doc
					b.SourceKey = "b"
					b.URL = "/b"
					p = nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &b}}}, o)
					fixtureCommit(t, s, p)
					b.URL = "/a"
					doc.URL = "/b"
					changes.Changes = append(changes.Changes, build.Change{Upsert: &b})
				}
				p = nextPrivate(t, s, changes, o)
			}
			before := objectFiles(t, s)
			counters, _ := json.Marshal(p.Counters)
			proof := provePrivate(t, s, p)
			for _, change := range proof.Changes {
				if change.After != nil {
					want := uint32(0)
					if change.After.SourceKey == "b" {
						want = 1
					}
					if change.ID != want {
						t.Fatalf("source %s got ID %d want %d", change.After.SourceKey, change.ID, want)
					}
				}
			}
			after := objectFiles(t, s)
			gotCounters, _ := json.Marshal(p.Counters)
			if !reflect.DeepEqual(before, after) || string(counters) != string(gotCounters) {
				t.Fatal("verification mutated source or preparation telemetry")
			}
		})
	}
}

// Forged records retain valid descriptors and pointer cardinalities. The envelope
// must accept them so the test exercises independent semantic derivation.
func forgePrivateLeaf(t testing.TB, p *build.Plan, role format.Role, mutate func(format.Record)) {
	t.Helper()
	var root *state.Root
	switch role {
	case format.RoleDocs:
		root = &p.Pointer.Docs
	case format.RoleKeys:
		root = &p.Pointer.URLs
	}
	r := root.Native()
	if r.Level != 1 || len(r.Entries) != 1 {
		t.Fatal("fixture needs one inline leaf entry")
	}
	old := r.Entries[0].Child
	for i, o := range p.Private {
		if o.Descriptor == old {
			record, err := format.DecodeRecord(o.Stored, old, format.Context{Private: true})
			if err != nil {
				t.Fatal(err)
			}
			mutate(record)
			raw, d, err := format.Encode(record)
			if err != nil {
				t.Fatal(err)
			}
			p.Private[i] = tree.Object{Descriptor: d, Stored: raw}
			r.Entries[0].Child = d
			*root = state.Root(r)
			return
		}
	}
	t.Fatal("private leaf not found")
}
func TestPrivateRejectsCanonicalForgeries(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"field-keys", "fingerprint", "document-url", "registry", "url-owner", "changed-input", "erased-input"} {
		t.Run(mode, func(t *testing.T) {
			s, p, _, _ := preparedEnvelope(t)
			switch mode {
			case "field-keys":
				forgePrivateLeaf(t, p, format.RoleDocs, func(r format.Record) { r.(*format.DocLeaf).Docs[0].FieldKeys[0].Keys = []string{"counterfeit"} })
			case "fingerprint":
				forgePrivateLeaf(t, p, format.RoleDocs, func(r format.Record) {
					r.(*format.DocLeaf).Docs[0].Fingerprint = format.Digest(fmt.Sprintf("%064x", 1))
				})
			case "document-url":
				forgePrivateLeaf(t, p, format.RoleDocs, func(r format.Record) { r.(*format.DocLeaf).Docs[0].URL = "/foreign" })
			case "registry":
				p.Pointer.IDs.Next++
				p.Pointer.IDs.Quarantine = append(p.Pointer.IDs.Quarantine, state.ReleasedID{ID: 1, Key: "foreign", Revision: 1})
			case "url-owner":
				forgePrivateLeaf(t, p, format.RoleKeys, func(r format.Record) { r.(*format.KeyLeaf).Rows[0].SourceKey = "/foreign" })
			case "changed-input":
				p.Changes.Changes[0].Upsert.Title = "foreign"
			case "erased-input":
				p.Changes.Changes = nil
			}
			e, err := checkEnvelope(context.Background(), s, p)
			if err != nil {
				t.Fatal("forgery failed envelope precondition", err)
			}
			if _, err = checkPrivate(context.Background(), s.Fetch, p, e); state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatal("canonical private forgery not rejected", err)
			}
		})
	}
}
func TestPrivateSparseBound(t *testing.T) {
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
	reads, fragments := 0, 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		reads++
		if d.Kind == format.KindFragment {
			fragments++
		}
		return s.Fetch(ctx, d)
	}
	proof, err := checkPrivate(context.Background(), fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	if proof.HoldersRead != 1 || proof.Analysed != 1 || fragments != 0 || reads >= 100 {
		t.Fatalf("unbounded verification: holders=%d analysed=%d fragments=%d fetches=%d", proof.HoldersRead, proof.Analysed, fragments, reads)
	}
	forged := *p
	forged.Pointer = p.Pointer
	forged.Pointer.Docs = p.Parent.Pointer.Docs
	attack, err := checkEnvelope(context.Background(), s, &forged)
	if err != nil {
		t.Fatal("reused-child attack failed envelope", err)
	}
	if _, err = checkPrivate(context.Background(), s.Fetch, &forged, attack); state.CodeOf(err) != state.CodeInvalidPlan {
		t.Fatal("unchanged parent docs root substituted for changed context", err)
	}
	t.Logf("512-holder private proof: holders=%d analysed=%d fragments=%d fetches=%d; parent docs level=%d entries=%d", proof.HoldersRead, proof.Analysed, fragments, reads, p.Parent.Pointer.Docs.Native().Level, len(p.Parent.Pointer.Docs.Native().Entries))
}
func TestPrivateTransitionScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	done := func() error {
		if !verified {
			return fmt.Errorf("transition assertion not executed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "private-transitions", Options: &godog.Options{Format: "progress", Paths: []string{"specs/transitions.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		for _, step := range []string{`^independently prepared initial and published transitions$`, `^a candidate with valid canonical envelope bytes$`, `^a published corpus with one changed holder$`} {
			s.Step(step, func() error { verified = false; return nil })
		}
		for _, step := range []struct {
			pattern, name string
			test          func(*testing.T)
		}{{`^private transitions are derived from their change sets$`, "valid", TestPrivateValidTransitions}, {`^its document contribution registry or URL root is forged$`, "forged", TestPrivateRejectsCanonicalForgeries}, {`^its private transition is independently verified$`, "bounded", TestPrivateSparseBound}} {
			s.Step(step.pattern, func() error { verified = t.Run(step.name, step.test); return done() })
		}
		for _, step := range []string{`^every valid private root and registry matches without source writes$`, `^private transition verification rejects the candidate$`, `^only that holder is analysed and no stored fragment is read$`} {
			s.Step(step, done)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("private transition scenarios failed")
	}
}
