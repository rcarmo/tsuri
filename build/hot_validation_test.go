package build

import (
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// A-SC026-023: state/analysis checks remain independent of public transport.
func privateHotState(t *testing.T) (*state.State, *index.PostingTree) {
	t.Helper()
	s := newSite(state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 2})
	s.apply(t, []Change{upsert(t, "a", "en", []string{"heron", "heron"}), upsert(t, "b", "en", []string{"heron"})})
	var docs []index.Analysed
	for id, d := range s.st.Docs {
		docs = append(docs, index.Analysed{ID: id, Analysis: d.Analysis})
	}
	terms, err := index.Postings(docs)
	if err != nil || len(terms) != 1 {
		t.Fatalf("one-key fixture: %v", err)
	}
	a := docs[0].Analysis
	tree, err := index.AssemblePostings(a.Version, a.Profile, terms[0], 1, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	st := s.st.Clone()
	validation, err := CheckWithColumns(st)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the entire ordinary posting closure, not merely the top leaf.
	var remove func(format.Descriptor)
	remove = func(descriptor format.Descriptor) {
		delete(st.Inventory, descriptor.Path())
		record, err := format.DecodeRecord(descriptor, s.files[descriptor.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch r := record.(type) {
		case *format.Directory:
			for _, child := range r.Entries {
				remove(child.Descriptor())
			}
		case *format.PostingsRoot:
			remove(r.Blocks.Descriptor())
		}
	}
	remove(validation.Postings[a.Profile])
	st.Postings[a.Profile] = map[string]format.DirEntry{"": entry(terms[0].Key, terms[0].Key, tree.Root)}
	for path, data := range tree.Files {
		st.Inventory[path] = uint32(len(data))
	}
	lexicalBytes, lexicalRoot, err := format.Encode(&format.Directory{Entries: []format.DirEntry{st.Postings[a.Profile][""]}})
	if err != nil {
		t.Fatal(err)
	}
	st.Inventory[lexicalRoot.Path()] = uint32(len(lexicalBytes))
	return st, tree
}

func TestUndeclaredHotStateRejected(t *testing.T) {
	st, _ := privateHotState(t)
	st.Options.PostingsLayout = ""
	if err := st.Validate(); state.CodeOf(err) != state.CodeCorrupt {
		t.Fatalf("undeclared hot layout admitted: %v", err)
	}
}

func TestCheckPostingsAlwaysChecksLexicalIdentity(t *testing.T) {
	s := newSite(state.Options{LeafBytes: 1024, Fanout: 2})
	s.apply(t, []Change{upsert(t, "a", "en", []string{"heron", "tide"})})
	st := s.st.Clone()
	e := st.Postings["en"][""]
	e.Low = "invented"
	st.Postings["en"][""] = e
	if err := CheckPostings(st, func(string) bool { return false }); CodeOf(err) != CodeInvalidState {
		t.Fatalf("false reused lexical range admitted: %v", err)
	}
}

func TestDeclaredHotStateValidation(t *testing.T) {
	st, tree := privateHotState(t)
	st.Options.PostingsLayout = state.HotPostingsLayout
	if err := st.Validate(); err != nil {
		t.Fatalf("declared private layout: %v", err)
	}
	if err := CheckPostings(st, func(string) bool { return false }); err != nil {
		t.Fatalf("complete declared closure: %v", err)
	}
	if _, err := CheckWithColumns(st); err != nil {
		t.Fatalf("exact private sized closure: %v", err)
	}
	for _, mutate := range []func(*state.State){
		func(s *state.State) { s.Docs[0].Analysis.Terms[0].Weight++ },
		func(s *state.State) { s.Docs[0].Analysis.Terms[0].Position++ },
		func(s *state.State) { s.Docs[0].Analysis.Terms[0].Surface = "different" },
		func(s *state.State) { s.Docs[0].Analysis.WordCount++ },
		func(s *state.State) { s.Docs[0].Analysis.Version = "foreign-analyser" },
		func(s *state.State) { s.Options.LeafBytes = format.MaxDecodedSize },
		func(s *state.State) { s.Docs[0].Analysis.Terms = nil },
		func(s *state.State) {
			for path := range tree.Files {
				if path != tree.Root.Path() {
					delete(s.Inventory, path)
					break
				}
			}
		},
	} {
		bad := st.Clone()
		mutate(bad)
		if err := CheckPostings(bad, func(string) bool { return false }); CodeOf(err) != CodeInvalidState {
			t.Fatalf("reused bad private closure admitted: %v", err)
		}
	}
	sink := MemorySink{}
	noop, err := Prepare(t.Context(), st, nil, sink)
	if err != nil || !noop.Unchanged || len(sink) != 0 {
		t.Fatalf("declared layout no-op changed: %v files=%d", err, len(sink))
	}
}

func TestPrivateHotStateFixtureOwnership(t *testing.T) {
	st, _ := privateHotState(t)
	st.Options.PostingsLayout = state.HotPostingsLayout
	before := st.Clone()
	if err := CheckPostings(st, func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st, before) {
		t.Fatal("private validation mutated input")
	}
}
