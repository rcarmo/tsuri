package build

import (
	"fmt"
	"reflect"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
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
	if st.FieldTrees.LexicalLeaves == nil {
		got.LexicalLeaves = nil
	}
	if st.FieldTrees.HotBlocks == nil {
		got.HotBlocks = nil
	}
	if st.FieldTrees.StatsBuckets == nil {
		got.StatsBuckets = nil
	}
	if st.FieldTrees.FieldObjects == nil {
		got.FieldObjects = nil
	}
	if st.FieldTrees.Documents == nil {
		got.Documents = nil
	}
	if st.FieldTrees.ProfileObjects == nil {
		got.ProfileObjects = nil
	}
	if !reflect.DeepEqual(got, st.FieldTrees) {
		return nil, &Error{CodeInvalidState, fmt.Errorf("field trees differ from live documents or exact objects")}
	}
	return files, nil
}

func deriveFieldTrees(st *state.State, metadata []string) (*state.FieldTrees, map[string][]byte, error) {
	checkpoint, files, _, err := deriveSelectedFieldTrees(st, metadata, nil, nil, nil, nil, nil, nil, nil, nil)
	return checkpoint, files, err
}

func deriveSelectedFieldTrees(st *state.State, metadata []string, selected map[string]bool, cached map[uint32]state.FieldDocumentAnalysis, reuse *state.FieldTrees, emitted *int, statsEncoded *int, blocksEncoded *int, lexicalEncoded *int, postingsConstructed *int) (*state.FieldTrees, map[string][]byte, int, error) {
	names := append([]string{}, metadata...)
	sort.Strings(names)
	// Validate even absent selected metadata and empty corpora before emission.
	if _, err := index.AnalyseDocumentFields(index.Document{}, names); err != nil {
		return nil, nil, 0, err
	}
	groups := map[string][]index.FieldDocument{}
	documents := map[uint32]state.FieldDocumentAnalysis{}
	analysed := 0
	for _, doc := range st.Docs {
		record, ok := cached[doc.ID]
		if !ok || record.Fingerprint != doc.Fingerprint {
			fields, err := index.AnalyseDocumentFields(index.Document{ID: doc.ID, Title: doc.Title, Extraction: doc.Extraction}, names)
			if err != nil {
				return nil, nil, 0, err
			}
			record = state.FieldDocumentAnalysis{Fingerprint: doc.Fingerprint, Fields: make([]state.FieldAnalysis, len(fields.Fields))}
			for i, field := range fields.Fields {
				record.Fields[i] = state.FieldAnalysis{Name: field.Name, Analysis: field.Analysis}
			}
			analysed++
		}
		documents[doc.ID] = record
		if selected != nil && !selected[doc.Analysis.Profile] {
			continue
		}
		fields := index.FieldDocument{ID: doc.ID, Fields: make([]index.FieldAnalysis, len(record.Fields))}
		for i, field := range record.Fields {
			fields.Fields[i] = index.FieldAnalysis{Name: field.Name, Analysis: field.Analysis}
		}
		groups[doc.Analysis.Profile] = append(groups[doc.Analysis.Profile], fields)
	}
	checkpoint := &state.FieldTrees{Layout: state.FieldTreesLayout, Metadata: names, Roots: map[string][]format.FieldRoot{}, Objects: map[string]uint32{}, ProfileObjects: map[string]map[string]uint32{}, Documents: documents, FieldObjects: map[string]map[string]map[string]uint32{}, StatsBuckets: map[string]map[string]map[uint32]format.DirEntry{}, HotBlocks: map[string]map[string]map[string][]state.FieldPostingBlock{}, LexicalLeaves: map[string]map[string][]state.FieldLexicalLeaf{}}
	files := map[string][]byte{}
	opt := index.Options{LeafBytes: st.Options.LeafBytes, DocsPerLeaf: st.Options.DocsPerLeaf, Fanout: st.Options.Fanout}
	for _, profile := range sortedKeys(groups) {
		fieldNames := map[string]bool{}
		for _, doc := range groups[profile] {
			for _, field := range doc.Fields {
				fieldNames[field.Name] = true
			}
		}
		reusable := map[string]bool{}
		if reuse != nil {
			for _, old := range reuse.Roots[profile] {
				if fieldNames[old.Name] && reuse.FieldObjects[profile][old.Name] != nil && sameFieldDocuments(documents, reuse.Documents, profile, old.Name) {
					reusable[old.Name] = true
				}
			}
		}
		construction := make([]index.FieldDocument, len(groups[profile]))
		for i, doc := range groups[profile] {
			construction[i].ID = doc.ID
			for _, field := range doc.Fields {
				if !reusable[field.Name] {
					construction[i].Fields = append(construction[i].Fields, field)
				}
			}
		}
		fields, err := index.PostingsByField(construction)
		if err != nil {
			return nil, nil, 0, err
		}
		if postingsConstructed != nil {
			*postingsConstructed += len(fields)
		}
		for name := range reusable {
			fields = append(fields, index.FieldPostings{Name: name})
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		checkpoint.ProfileObjects[profile] = map[string]uint32{}
		checkpoint.FieldObjects[profile] = map[string]map[string]uint32{}
		checkpoint.StatsBuckets[profile] = map[string]map[uint32]format.DirEntry{}
		checkpoint.HotBlocks[profile] = map[string]map[string][]state.FieldPostingBlock{}
		checkpoint.LexicalLeaves[profile] = map[string][]state.FieldLexicalLeaf{}
		for _, field := range fields {
			var root format.FieldRoot
			var buckets map[uint32]format.DirEntry
			hot := map[string][]state.FieldPostingBlock{}
			var lexical []state.FieldLexicalLeaf
			sizes := map[string]uint32{}
			reused := false
			if reusable[field.Name] {
				for _, old := range reuse.Roots[profile] {
					if old.Name == field.Name && reuse.FieldObjects[profile][field.Name] != nil {
						root = old
						buckets = cloneStatsBuckets(reuse.StatsBuckets[profile][field.Name])
						hot = cloneHotBlocks(reuse.HotBlocks[profile][field.Name])
						lexical = cloneLexicalLeaves(reuse.LexicalLeaves[profile][field.Name])
						for path, size := range reuse.FieldObjects[profile][field.Name] {
							sizes[path] = size
						}
						reused = true
						break
					}
				}
			}
			if !reused {
				if emitted != nil {
					*emitted += 1
				}
				var prior *index.FieldTreeCheckpoint
				var lengths []index.FieldLength
				if reuse != nil {
					prior = &index.FieldTreeCheckpoint{StatsBuckets: reuse.StatsBuckets[profile][field.Name], Hot: indexHotBlocks(reuse.HotBlocks[profile][field.Name], field, opt), Lexical: indexLexicalLeaves(reuse.LexicalLeaves[profile][field.Name])}
					lengths = fieldLengths(reuse.Documents, profile, field.Name)
				}
				result, buildErr := index.BuildFieldTreeCheckpoint(field, opt, prior, lengths)
				if buildErr != nil {
					return nil, nil, 0, buildErr
				}
				root = result.Root
				buckets = result.StatsBuckets
				if lexicalEncoded != nil {
					*lexicalEncoded += result.LexicalLeavesEncoded
				}
				for _, leaf := range result.Lexical {
					lexical = append(lexical, state.FieldLexicalLeaf{Entry: leaf.Entry, Stored: leaf.Stored})
					d := leaf.Entry.Descriptor()
					sizes[d.Path()] = d.StoredSize
				}
				if blocksEncoded != nil {
					*blocksEncoded += result.PostingBlocksEncoded
				}
				for key, tree := range result.Hot {
					for _, block := range tree.Blocks {
						hot[key] = append(hot[key], state.FieldPostingBlock{Low: block.Low, High: block.High, Leaf: block.Leaf, Descriptor: block.Descriptor, Stored: block.Stored})
						sizes[block.Descriptor.Path()] = block.Descriptor.StoredSize
					}
				}
				if statsEncoded != nil {
					*statsEncoded += result.StatsBucketsEncoded
				}
				for _, bucket := range buckets {
					d := bucket.Descriptor()
					sizes[d.Path()] = d.StoredSize
				}
				for path, data := range result.Files {
					files[path] = data
					sizes[path] = uint32(len(data))
				}
			}
			checkpoint.Roots[profile] = append(checkpoint.Roots[profile], root)
			checkpoint.FieldObjects[profile][field.Name] = sizes
			checkpoint.StatsBuckets[profile][field.Name] = buckets
			checkpoint.HotBlocks[profile][field.Name] = hot
			checkpoint.LexicalLeaves[profile][field.Name] = lexical
			for path, size := range sizes {
				checkpoint.ProfileObjects[profile][path] = size
				checkpoint.Objects[path] = size
			}
		}
	}
	return checkpoint, files, analysed, nil
}

func prepareIncrementalFields(candidate, parent *state.State, metadata []string, dirty map[string]bool, migrate bool, cached map[uint32]state.FieldDocumentAnalysis, emitted *int, statsEncoded *int, blocksEncoded *int, lexicalEncoded *int, postingsConstructed *int) (*state.FieldTrees, map[string][]byte, int, int, error) {
	full := migrate || parent.FieldTrees == nil || len(parent.FieldTrees.ProfileObjects) != len(parent.FieldTrees.Roots) || parent.FieldTrees.FieldObjects == nil || parent.FieldTrees.StatsBuckets == nil || parent.FieldTrees.HotBlocks == nil || parent.FieldTrees.LexicalLeaves == nil || candidate.Options != parent.Options
	selected := dirty
	if full {
		selected = nil
	}
	if migrate || parent.FieldTrees == nil || parent.FieldTrees.ProfileObjects == nil {
		cached = nil
	}
	if cached == nil {
		full = true
		selected = nil
	}
	checkpoint, files, analysed, err := deriveSelectedFieldTrees(candidate, metadata, selected, cached, func() *state.FieldTrees {
		if full {
			return nil
		}
		return parent.FieldTrees
	}(), emitted, statsEncoded, blocksEncoded, lexicalEncoded, postingsConstructed)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	rebuilt := len(checkpoint.Roots)
	if !full {
		for profile, roots := range parent.FieldTrees.Roots {
			if dirty[profile] {
				continue
			}
			checkpoint.Roots[profile] = append([]format.FieldRoot(nil), roots...)
			sizes := map[string]uint32{}
			for path, size := range parent.FieldTrees.ProfileObjects[profile] {
				sizes[path] = size
				checkpoint.Objects[path] = size
			}
			checkpoint.ProfileObjects[profile] = sizes
			checkpoint.FieldObjects[profile] = map[string]map[string]uint32{}
			checkpoint.StatsBuckets[profile] = map[string]map[uint32]format.DirEntry{}
			checkpoint.HotBlocks[profile] = map[string]map[string][]state.FieldPostingBlock{}
			checkpoint.LexicalLeaves[profile] = map[string][]state.FieldLexicalLeaf{}
			for name, leaves := range parent.FieldTrees.LexicalLeaves[profile] {
				checkpoint.LexicalLeaves[profile][name] = cloneLexicalLeaves(leaves)
			}
			for name, blocks := range parent.FieldTrees.HotBlocks[profile] {
				checkpoint.HotBlocks[profile][name] = cloneHotBlocks(blocks)
			}
			for name, buckets := range parent.FieldTrees.StatsBuckets[profile] {
				checkpoint.StatsBuckets[profile][name] = cloneStatsBuckets(buckets)
			}
			for name, objects := range parent.FieldTrees.FieldObjects[profile] {
				copy := map[string]uint32{}
				for path, size := range objects {
					copy[path] = size
				}
				checkpoint.FieldObjects[profile][name] = copy
			}
		}
	}
	return checkpoint, files, analysed, rebuilt, nil
}

func sameFieldDocuments(current, previous map[uint32]state.FieldDocumentAnalysis, profile, name string) bool {
	find := func(record state.FieldDocumentAnalysis) *analysis.Analysis {
		for i := range record.Fields {
			field := &record.Fields[i]
			if field.Name == name && field.Analysis.Profile == profile {
				return &field.Analysis
			}
		}
		return nil
	}
	currentCount := 0
	for id, record := range current {
		field := find(record)
		if field == nil {
			continue
		}
		currentCount++
		old := find(previous[id])
		if old == nil || field.Version != old.Version || field.WordCount != old.WordCount || (field.Terms == nil) != (old.Terms == nil) || !slices.Equal(field.Terms, old.Terms) {
			return false
		}
	}
	previousCount := 0
	for _, record := range previous {
		if find(record) != nil {
			previousCount++
		}
	}
	return currentCount == previousCount
}

func cloneStatsBuckets(source map[uint32]format.DirEntry) map[uint32]format.DirEntry {
	out := map[uint32]format.DirEntry{}
	for bucket, entry := range source {
		out[bucket] = entry
	}
	return out
}

func fieldLengths(records map[uint32]state.FieldDocumentAnalysis, profile, name string) []index.FieldLength {
	var out []index.FieldLength
	for id, record := range records {
		for _, field := range record.Fields {
			if field.Name == name && field.Analysis.Profile == profile {
				out = append(out, index.FieldLength{ID: id, Words: field.Analysis.WordCount})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func cloneHotBlocks(source map[string][]state.FieldPostingBlock) map[string][]state.FieldPostingBlock {
	out := map[string][]state.FieldPostingBlock{}
	for key, blocks := range source {
		for _, block := range blocks {
			copy := block
			copy.Stored = append([]byte(nil), block.Stored...)
			if block.Leaf != nil {
				leaf := *block.Leaf
				leaf.Terms = append([]format.TermPostings(nil), block.Leaf.Terms...)
				for i, term := range leaf.Terms {
					term.Surfaces = append([]string(nil), term.Surfaces...)
					term.Docs = append([]format.DocPosting(nil), term.Docs...)
					for j, doc := range term.Docs {
						doc.Runs = append([]format.Run(nil), doc.Runs...)
						for k, run := range doc.Runs {
							run.Positions = append([]uint32(nil), run.Positions...)
							doc.Runs[k] = run
						}
						term.Docs[j] = doc
					}
					leaf.Terms[i] = term
				}
				copy.Leaf = &leaf
			}
			out[key] = append(out[key], copy)
		}
	}
	return out
}

func indexHotBlocks(source map[string][]state.FieldPostingBlock, field index.FieldPostings, opt index.Options) map[string]index.HotPostingCheckpoint {
	out := map[string]index.HotPostingCheckpoint{}
	for key, blocks := range source {
		checkpoint := index.HotPostingCheckpoint{Options: opt, Analyser: field.Analyser, Profile: field.Profile, Key: key}
		for _, block := range blocks {
			checkpoint.Blocks = append(checkpoint.Blocks, index.PostingBlock{Low: block.Low, High: block.High, Leaf: block.Leaf, Descriptor: block.Descriptor, Stored: block.Stored})
		}
		out[key] = checkpoint
	}
	return out
}

func cloneLexicalLeaves(source []state.FieldLexicalLeaf) []state.FieldLexicalLeaf {
	var out []state.FieldLexicalLeaf
	for _, leaf := range source {
		out = append(out, state.FieldLexicalLeaf{Entry: leaf.Entry, Stored: append([]byte(nil), leaf.Stored...)})
	}
	return out
}

func indexLexicalLeaves(source []state.FieldLexicalLeaf) []index.LexicalPostingCheckpoint {
	var out []index.LexicalPostingCheckpoint
	for _, leaf := range source {
		out = append(out, index.LexicalPostingCheckpoint{Entry: leaf.Entry, Stored: leaf.Stored})
	}
	return out
}
