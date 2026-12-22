package build

import (
	"bytes"
	"context"
	"slices"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

type dirtyTermUpdate struct {
	key, field string
	additions  map[uint32]format.Posting // docID -> new absolute-ID Posting
}

func (u *dirtyTermUpdate) treeKey() format.Key {
	return format.TermKey(u.key, u.field)
}

func compareProfileTerm(profA, keyA, fldA, profB, keyB, fldB string) int {
	if c := strings.Compare(profA, profB); c != 0 {
		return c
	}
	if c := strings.Compare(keyA, keyB); c != 0 {
		return c
	}
	return strings.Compare(fldA, fldB)
}

func extractAbsolutePostings(ctx context.Context, fetch tree.Fetch, profile string, old format.Term) ([]format.Posting, error) {
	if !old.Body.Chunked {
		out := make([]format.Posting, len(old.Body.Postings))
		var abs uint32
		for i, p := range old.Body.Postings {
			abs += p.DocDelta
			p.DocDelta = abs
			out[i] = p
		}
		return out, nil
	}
	pc := tree.Collection{
		Role:    format.RolePostings,
		Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: old.Field, Key: old.Key},
	}
	var out []format.Posting
	err := tree.Walk(ctx, fetch, pc, old.Body.Root, nil, func(item tree.Item) (bool, error) {
		val, e := pc.Value(item)
		if e != nil {
			return false, e
		}
		out = append(out, val.(format.Posting))
		return true, nil
	})
	return out, err
}

func applyDirtyPostings(ctx context.Context, profile, field, key string, existing []format.Posting, touchedIDs map[uint32]bool, additions map[uint32]format.Posting, sink func(tree.Object) error) (*format.Term, []byte, error) {
	merged := make([]format.Posting, 0, len(existing)+len(additions))
	for _, p := range existing {
		if !touchedIDs[p.DocDelta] {
			merged = append(merged, p)
		}
	}
	for _, p := range additions {
		merged = append(merged, p)
	}
	if len(merged) == 0 {
		return nil, nil, nil
	}
	slices.SortFunc(merged, func(a, b format.Posting) int {
		if a.DocDelta < b.DocDelta {
			return -1
		}
		if a.DocDelta > b.DocDelta {
			return 1
		}
		return 0
	})
	term, objs, err := index.AssembleTermFromPostings(ctx, profile, field, key, merged)
	if err != nil {
		return nil, nil, err
	}
	for _, o := range objs {
		if err := sink(o); err != nil {
			return nil, nil, err
		}
	}
	raw, err := format.MarshalValue(term)
	if err != nil {
		return nil, nil, err
	}
	return &term, raw, nil
}

// mergeCachedProfileTerms streams terms.bin merged with dirtyUpdates, writing candidate.terms.bin
// and building each profile's Terms root with clean-leaf reuse.
func mergeCachedProfileTerms(
	ctx context.Context,
	reader *state.TermStreamReader,
	writer *state.TermStreamWriter,
	profiles []string,
	parentProfiles map[string]format.Profile,
	touchedByProfile map[string]map[uint32]bool,
	dirtyByProfile map[string][]*dirtyTermUpdate,
	fetchPublic tree.Fetch,
	hasPublic func(format.Descriptor) bool,
	sink func(tree.Object) error,
) (map[string]format.Root, error) {
	roots := make(map[string]format.Root, len(profiles))
	var curRow state.CachedTermRow
	var haveRow bool
	advanceReader := func() error {
		r, ok, err := reader.Next()
		if err != nil {
			return err
		}
		curRow, haveRow = r, ok
		return nil
	}
	if err := advanceReader(); err != nil {
		return nil, err
	}

	for _, prof := range profiles {
		// Drain any reader rows belonging to profiles earlier in sort order that became empty.
		for haveRow && curRow.Profile < prof {
			// Every document in that profile was removed; omit its rows.
			if err := advanceReader(); err != nil {
				return nil, err
			}
		}

		updates := dirtyByProfile[prof]
		slices.SortFunc(updates, func(a, b *dirtyTermUpdate) int {
			return format.Compare(a.treeKey(), b.treeKey())
		})
		var deletedKeys []format.Key
		touched := touchedByProfile[prof]

		collection := index.TermsCollection(prof)
		var reuse *tree.ReusePolicy
		if parent, ok := parentProfiles[prof]; ok && hasPublic != nil {
			if entries, e := tree.LevelOneEntries(ctx, fetchPublic, collection, parent.Terms); e == nil && len(entries) > 0 {
				reuse = &tree.ReusePolicy{
					ParentEntries: entries,
					DirtyRange: func(low, high format.Key) bool {
						idx := sort.Search(len(deletedKeys), func(i int) bool {
							return format.Compare(deletedKeys[i], low) >= 0
						})
						return idx < len(deletedKeys) && format.Compare(deletedKeys[idx], high) <= 0
					},
					ObjectExists: hasPublic,
				}
			}
		}

		uIdx := 0
		root, err := tree.BuildLazyStream(ctx, collection, reuse, func() (tree.LazyItem, bool, error) {
			for {
				inStream := haveRow && curRow.Profile == prof
				inUpdates := uIdx < len(updates)
				if !inStream && !inUpdates {
					return tree.LazyItem{}, false, nil
				}
				cmp := 1
				if inStream && inUpdates {
					cmp = compareProfileTerm(prof, curRow.Key, curRow.Field, prof, updates[uIdx].key, updates[uIdx].field)
				} else if inStream {
					cmp = -1
				}

				if cmp < 0 {
					// Unchanged term from terms.bin!
					row := curRow
					if err := advanceReader(); err != nil {
						return tree.LazyItem{}, false, err
					}
					if err := writer.WriteRow(row); err != nil {
						return tree.LazyItem{}, false, err
					}
					tk := format.TermKey(row.Key, row.Field)
					rawCopy := row.RawCBOR
					return tree.LazyItem{
						Key:  tk,
						Size: uint32(len(rawCopy)),
						Materialise: func() (tree.Item, error) {
							return collection.RawItem(tk, rawCopy, nil)
						},
					}, true, nil
				}

				// Dirty term (either modifying an existing term or inserting a new one).
				u := updates[uIdx]
				uIdx++
				var existing []format.Posting
				var oldRaw []byte
				if cmp == 0 {
					oldRaw = curRow.RawCBOR
					var oldTerm format.Term
					if err := format.UnmarshalValue(oldRaw, &oldTerm); err != nil {
						return tree.LazyItem{}, false, err
					}
					var err error
					existing, err = extractAbsolutePostings(ctx, fetchPublic, prof, oldTerm)
					if err != nil {
						return tree.LazyItem{}, false, err
					}
					if err := advanceReader(); err != nil {
						return tree.LazyItem{}, false, err
					}
				}
				newTerm, newRaw, err := applyDirtyPostings(ctx, prof, u.field, u.key, existing, touched, u.additions, sink)
				if err != nil {
					return tree.LazyItem{}, false, err
				}
				tk := format.TermKey(u.key, u.field)
				if newTerm == nil {
					deletedKeys = append(deletedKeys, tk)
					continue
				}
				if err := writer.WriteRow(state.CachedTermRow{
					Profile: prof,
					Key:     u.key,
					Field:   u.field,
					RawCBOR: newRaw,
				}); err != nil {
					return tree.LazyItem{}, false, err
				}
				changed := cmp != 0 || !bytes.Equal(newRaw, oldRaw)
				termVal := *newTerm
				return tree.LazyItem{
					Key:   tk,
					Dirty: changed,
					Size:  uint32(len(newRaw)),
					Materialise: func() (tree.Item, error) {
						return collection.TrustedItem(termVal)
					},
				}, true, nil
			}
		}, sink)
		if err != nil {
			return nil, err
		}
		roots[prof] = root
	}
	return roots, nil
}
