package build

import (
	"fmt"
	"reflect"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// WithSearchableFields explicitly requests candidate field-manifest emission.
func WithSearchableFields(metadata []string) Option {
	return func(c *config) { c.fieldsRequested = true; c.metadata = append([]string{}, metadata...) }
}

// PrepareFieldTrees derives a private field checkpoint without mutating st.
func PrepareFieldTrees(st *state.State, metadata []string) (*state.State, map[string][]byte, error) {
	if st == nil {
		return nil, nil, &Error{CodeInvalidState, fmt.Errorf("nil field state")}
	}
	if err := st.Validate(); err != nil {
		return nil, nil, &Error{CodeInvalidState, err}
	}
	if err := checkDocuments(st); err != nil {
		return nil, nil, err
	}
	checkpoint, files, err := deriveFieldTrees(st, metadata)
	if err != nil {
		return nil, nil, &Error{CodeInvalidState, err}
	}
	candidate := st.Clone()
	candidate.FieldTrees = checkpoint
	if err := candidate.Validate(); err != nil {
		return nil, nil, &Error{CodeInvalidState, err}
	}
	return candidate, files, nil
}

// CheckFieldTrees reconstructs the private field checkpoint from live documents.
func CheckFieldTrees(st *state.State) (map[string][]byte, error) {
	if st == nil {
		return nil, &Error{CodeInvalidState, fmt.Errorf("nil field state")}
	}
	if err := st.Validate(); err != nil {
		return nil, &Error{CodeInvalidState, err}
	}
	if st.FieldTrees == nil {
		return nil, &Error{CodeInvalidState, fmt.Errorf("missing field checkpoint")}
	}
	if err := checkDocuments(st); err != nil {
		return nil, err
	}
	got, files, err := deriveFieldTrees(st, st.FieldTrees.Metadata)
	if err != nil {
		return nil, &Error{CodeInvalidState, err}
	}
	got.Published = st.FieldTrees.Published
	if !reflect.DeepEqual(got, st.FieldTrees) {
		return nil, &Error{CodeInvalidState, fmt.Errorf("field trees differ from live documents or exact objects")}
	}
	return files, nil
}

func deriveFieldTrees(st *state.State, metadata []string) (*state.FieldTrees, map[string][]byte, error) {
	names := append([]string{}, metadata...)
	sort.Strings(names)
	// Validate even absent selected metadata and empty corpora before emission.
	if _, err := index.AnalyseDocumentFields(index.Document{}, names); err != nil {
		return nil, nil, err
	}
	groups := map[string][]index.FieldDocument{}
	for _, doc := range st.Docs {
		fields, err := index.AnalyseDocumentFields(index.Document{ID: doc.ID, Title: doc.Title, Extraction: doc.Extraction}, names)
		if err != nil {
			return nil, nil, err
		}
		groups[doc.Analysis.Profile] = append(groups[doc.Analysis.Profile], fields)
	}
	checkpoint := &state.FieldTrees{Layout: state.FieldTreesLayout, Metadata: names, Roots: map[string][]format.FieldRoot{}, Objects: map[string]uint32{}}
	files := map[string][]byte{}
	opt := index.Options{LeafBytes: st.Options.LeafBytes, DocsPerLeaf: st.Options.DocsPerLeaf, Fanout: st.Options.Fanout}
	for _, profile := range sortedKeys(groups) {
		roots, objects, err := index.BuildFieldTrees(groups[profile], opt)
		if err != nil {
			return nil, nil, err
		}
		checkpoint.Roots[profile] = roots
		for path, data := range objects {
			files[path] = data
			checkpoint.Objects[path] = uint32(len(data))
		}
	}
	return checkpoint, files, nil
}
