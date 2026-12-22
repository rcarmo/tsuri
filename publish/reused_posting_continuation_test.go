package publish

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

type untouchedPostingHost struct{ calls int }

func (h *untouchedPostingHost) Read(context.Context, string, uint32) ([]byte, error) {
	h.calls++
	return nil, fmt.Errorf("unexpected host read")
}
func (h *untouchedPostingHost) Put(context.Context, string, []byte) error {
	h.calls++
	return fmt.Errorf("unexpected host put")
}
func (h *untouchedPostingHost) Head(context.Context) (HeadState, error) {
	h.calls++
	return HeadState{}, fmt.Errorf("unexpected host head")
}
func (h *untouchedPostingHost) SwapHead(context.Context, string, []byte) error {
	h.calls++
	return fmt.Errorf("unexpected host swap")
}

func reusedPostingFixture(t *testing.T) (*state.Store, *build.Plan, []build.Document, format.Descriptor) {
	t.Helper()
	ctx := context.Background()
	s, _, doc, opts := preparedEnvelope(t)
	extraction, err := analysis.ExtractText(strings.Repeat("alpha beta ", 640), "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	docs := make([]build.Document, 400)
	input := build.ChangeSet{Complete: true}
	for i := range docs {
		docs[i] = doc
		docs[i].SourceKey = fmt.Sprintf("key-%04d", i)
		docs[i].URL = fmt.Sprintf("/doc-%04d", i)
		docs[i].Extraction = extraction
		input.Changes = append(input.Changes, build.Change{Upsert: &docs[i]})
	}
	first := nextPrivate(t, s, input, opts)
	if err = CheckPlan(ctx, s, first); err != nil {
		t.Fatal(err)
	}
	fixtureCommit(t, s, first)
	opts.Client = nil
	docs[200].Title = "changed title"
	p := nextPrivate(t, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[200]}}}, opts)
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}
	parentItem, ok, err := tree.Lookup(ctx, s.Fetch, collection, p.ParentManifest.Profiles[0].Terms, format.TermKey("alpha", "body"))
	if err != nil || !ok || p.Counters.DocumentsAnalysed != 1 {
		t.Fatalf("fixture did not analyse one title-only edit: counters=%+v err=%v", p.Counters, err)
	}
	item, ok, err := tree.Lookup(ctx, s.Fetch, collection, p.Manifest.Profiles[0].Terms, format.TermKey("alpha", "body"))
	if err != nil || !ok {
		t.Fatal("missing common term", err)
	}
	value, err := collection.Value(item)
	if err != nil {
		t.Fatal(err)
	}
	term := value.(format.Term)
	parentValue, err := collection.Value(parentItem)
	if err != nil || !reflect.DeepEqual(parentValue, value) {
		t.Fatal("title-only edit changed the body term", err)
	}
	if !term.Body.Chunked || term.DF != 400 {
		t.Fatal("fixture has no canonical chunked posting term")
	}
	postingCollection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: "alpha"}}
	chunks := map[format.Digest]format.Descriptor{}
	var selected format.Descriptor
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		raw, e := s.Fetch(ctx, d)
		if d.Kind == format.KindPostingChunk {
			chunks[d.Digest] = d
			record, e := format.DecodeRecord(raw, d, postingCollection.Context)
			if e != nil {
				return nil, e
			}
			var id uint32
			for _, row := range record.(*format.PostingChunk).Postings {
				id += row.DocDelta
				if id == 200 {
					selected = d
				}
			}
		}
		return raw, e
	}
	if err = tree.VerifyCanonical(ctx, fetch, postingCollection, term.Body.Root, nil); err != nil {
		t.Fatal(err)
	}
	if len(chunks) < 2 || selected.Kind != format.KindPostingChunk {
		t.Fatalf("fixture needs distant and selected posting chunks%d", len(chunks))
	}
	for _, o := range p.Public {
		if _, exists := chunks[o.Descriptor.Digest]; exists {
			t.Fatal("title edit uploaded body postings")
		}
	}
	for _, d := range p.Released {
		if _, exists := chunks[d.Digest]; exists {
			t.Fatal("title edit released body postings")
		}
	}
	if err = CheckPlan(ctx, s, p); err != nil {
		t.Fatal("valid reused plan", err)
	}
	return s, p, docs, selected
}

func addPostingObjects(p *build.Plan, objects []tree.Object) {
	for _, object := range objects {
		if !slices.ContainsFunc(p.Public, func(o tree.Object) bool { return o.Descriptor.Digest == object.Descriptor.Digest }) {
			p.Public = append(p.Public, object)
		}
	}
	sort.Slice(p.Public, func(i, j int) bool { return p.Public[i].Descriptor.Digest < p.Public[j].Descriptor.Digest })
}

func TestReusedPostingPlanRejection(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"stale-weight", "wrong-field", "missing-reused-chunk"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, docs, selected := reusedPostingFixture(t)
			var restore func()
			if mode == "missing-reused-chunk" {
				path := filepath.Join(s.Dir(), "objects", string(selected.Digest)+".cbor.gz")
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Remove(path); err != nil {
					t.Fatal(err)
				}
				restore = func() {
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if mode == "stale-weight" {
					documents := make([]index.FieldDocument, len(docs))
					for i, doc := range docs {
						documents[i] = index.FieldDocument{ID: uint32(i), Analysis: analysis.AnalyseDocument(doc.Extraction)}
					}
					documents[200].Analysis.Terms[0].Weight = 48
					built, err := index.BuildTerms(ctx, "en", "body", documents)
					if err != nil {
						t.Fatal(err)
					}
					oldRoot, oldErr := format.PayloadCBOR(format.Node(p.Manifest.Profiles[0].Terms))
					forgedRoot, forgedErr := format.PayloadCBOR(format.Node(built.Root))
					if oldErr != nil || forgedErr != nil || bytes.Equal(oldRoot, forgedRoot) {
						t.Fatal("stale weight did not change the canonical body root", oldErr, forgedErr)
					}
					p.Manifest.Profiles[0].Terms = built.Root
					addPostingObjects(p, built.Objects)
				} else {
					p.Manifest.Profiles[0].Terms = p.ParentManifest.Profiles[0].Terms
				}
				resealPublicManifest(t, p)
			}
			envelope, err := checkEnvelope(ctx, s, p)
			if err != nil {
				t.Fatal("forgery did not pass envelope", err)
			}
			private, err := checkPrivate(ctx, s.Fetch, p, envelope)
			if err != nil {
				t.Fatal("forgery did not pass private proof", err)
			}
			want := state.CodeInvalidPlan
			if mode == "missing-reused-chunk" {
				want = state.CodeCorruptState
			}
			if _, err = checkPublic(ctx, s.Fetch, p, envelope, private); state.CodeOf(err) != want {
				t.Fatal("forged reused posting root did not fail public proof with the required code", err)
			}
			before := objectFiles(t, s)
			manifestBefore, err := format.CanonicalCBOR(p.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			counters := fmt.Sprintf("%+v", p.Counters)
			if err = CheckPlan(ctx, s, p); state.CodeOf(err) != want {
				t.Fatalf("A-SC026-023: %s code%v want%s", mode, err, want)
			}
			host := &untouchedPostingHost{}
			receipt, err := Publish(ctx, s, host, p, Options{Verify: VerifyCandidate})
			if state.CodeOf(err) != want || receipt != nil || host.calls != 0 {
				t.Fatalf("A-SC007-007: err%v receipt%v host%d", err, receipt, host.calls)
			}
			afterManifest, err := format.CanonicalCBOR(p.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, objectFiles(t, s)) || !bytes.Equal(manifestBefore, afterManifest) || counters != fmt.Sprintf("%+v", p.Counters) {
				t.Fatal("rejected proof mutated source or plan")
			}
			if restore != nil {
				restore()
				if err = CheckPlan(ctx, s, p); err != nil {
					t.Fatal("repaired reused dependency retry", err)
				}
			}
		})
	}
}

func TestReusedPostingExactDelta(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"orphan-posting", "missing-addition", "erased-release"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, p, _, _ := reusedPostingFixture(t)
			switch mode {
			case "orphan-posting":
				collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: "orphan"}}
				item, err := collection.Item(format.Posting{DocDelta: 200, WordCount: 1, Surfaces: []string{"orphan"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}})
				if err != nil {
					t.Fatal(err)
				}
				built, err := tree.Build(ctx, collection, []tree.Item{item})
				if err != nil {
					t.Fatal(err)
				}
				addPostingObjects(p, built.Objects)
			case "missing-addition":
				found := false
				for i, o := range p.Public {
					if o.Descriptor.Kind == format.KindFragment {
						p.Public = append(p.Public[:i], p.Public[i+1:]...)
						found = true
						break
					}
				}
				if !found {
					t.Fatal("no fragment addition")
				}
			case "erased-release":
				if len(p.Released) == 0 {
					t.Fatal("no release delta")
				}
				p.Released = nil
			}
			e, err := checkEnvelope(ctx, s, p)
			if err != nil {
				t.Fatal("delta forgery did not pass envelope", err)
			}
			private, err := checkPrivate(ctx, s.Fetch, p, e)
			if err != nil {
				t.Fatal("private proof", err)
			}
			public, err := checkPublic(ctx, s.Fetch, p, e, private)
			if err != nil {
				t.Fatal("public proof", err)
			}
			if err = checkDelta(ctx, s.Fetch, p, e, private, public); state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatal("exact delta accepted forged inventory", err)
			}
			before := objectFiles(t, s)
			host := &untouchedPostingHost{}
			receipt, err := Publish(ctx, s, host, p, Options{Verify: VerifyCandidate})
			if state.CodeOf(err) != state.CodeInvalidPlan || receipt != nil || host.calls != 0 || !reflect.DeepEqual(before, objectFiles(t, s)) {
				t.Fatalf("A-SC026-024: rejected inventory err%v receipt%v host%d", err, receipt, host.calls)
			}
		})
	}
}
