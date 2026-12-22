package build

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"sort"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

type dirtyTermUpdate struct {
	key       string
	field     uint8
	additions map[uint32]format.DocPosting // docID -> new absolute-ID DocPosting
}

func (u *dirtyTermUpdate) treeKey() format.Key {
	return format.TermKey(u.key, u.field)
}

func postingCollection(profile string, field uint8, key string) tree.Collection {
	return tree.Collection{
		Role:    format.RolePostings,
		Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: strconv.FormatUint(uint64(field), 10), Key: key},
	}
}

func chunkedTermUnchanged(ctx context.Context, fetch tree.Fetch, profile string, old format.Term, touchedIDs map[uint32]bool, additions map[uint32]format.DocPosting) bool {
	if !old.Body.Chunked || len(touchedIDs) > 4 {
		return false
	}
	pc := postingCollection(profile, old.Field, old.Key)
	for id := range touchedIDs {
		newPost, hasNew := additions[id]
		item, hasOld, err := tree.Lookup(ctx, fetch, pc, old.Body.Root, format.IDKey(id))
		if err != nil || hasOld != hasNew {
			return false
		}
		if hasOld {
			val, err := pc.Value(item)
			if err != nil || !reflect.DeepEqual(val.(format.DocPosting), newPost) {
				return false
			}
		}
	}
	for id := range additions {
		if !touchedIDs[id] {
			return false
		}
	}
	return true
}

func extractDocPostings(ctx context.Context, fetch tree.Fetch, profile string, old format.Term) ([]format.DocPosting, error) {
	if !old.Body.Chunked {
		return format.UnpackPostings(old.Key, old.Surfaces, old.Body.Postings)
	}
	pc := postingCollection(profile, old.Field, old.Key)
	var out []format.DocPosting
	err := tree.Walk(ctx, fetch, pc, old.Body.Root, nil, func(item tree.Item) (bool, error) {
		val, e := pc.Value(item)
		if e != nil {
			return false, e
		}
		out = append(out, val.(format.DocPosting))
		return true, nil
	})
	return out, err
}

func applyDirtyPostings(ctx context.Context, profile string, field uint8, key string, existing []format.DocPosting, touchedIDs map[uint32]bool, additions map[uint32]format.DocPosting, sink func(tree.Object) error) (*format.Term, uint32, error) {
	merged := make([]format.DocPosting, 0, len(existing)+len(additions))
	for _, p := range existing {
		if !touchedIDs[p.DocID] {
			merged = append(merged, p)
		}
	}
	for _, p := range additions {
		merged = append(merged, p)
	}
	if len(merged) == 0 {
		return nil, 0, nil
	}
	slices.SortFunc(merged, func(a, b format.DocPosting) int {
		return cmp.Compare(a.DocID, b.DocID)
	})
	term, objs, err := index.AssembleTermFromPostings(ctx, profile, field, key, merged)
	if err != nil {
		return nil, 0, err
	}
	for _, o := range objs {
		if err := sink(o); err != nil {
			return nil, 0, err
		}
	}
	sz, err := format.CBORSize(term)
	if err != nil {
		return nil, 0, err
	}
	return &term, uint32(sz), nil
}

// mergeParentProfileTerms builds each active profile's Terms tree directly from
// parent ProfileIndex.Terms in --index-dir merged with dirtyByProfile, skipping
// clean leaves in O(1) without reading them from disk and storing zero private
// duplicate term CBOR!
func mergeParentProfileTerms(
	ctx context.Context,
	profiles []string,
	parentProfiles map[string]format.ProfileIndex,
	touchedByProfile map[string]map[uint32]bool,
	dirtyByProfile map[string][]*dirtyTermUpdate,
	fetchPublic tree.Fetch,
	hasPublic func(format.Descriptor) bool,
	sink func(tree.Object) error,
) (map[string]format.Root, error) {
	roots := make(map[string]format.Root, len(profiles))
	for _, prof := range profiles {
		updates := dirtyByProfile[prof]
		slices.SortFunc(updates, func(a, b *dirtyTermUpdate) int {
			return format.Compare(a.treeKey(), b.treeKey())
		})
		touched := touchedByProfile[prof]
		collection := index.TermsCollection(prof)

		var parentEntries []format.Entry
		if parent, ok := parentProfiles[prof]; ok && len(parent.Terms.Entries) > 0 {
			var err error
			parentEntries, err = tree.LevelOneEntries(ctx, fetchPublic, collection, parent.Terms)
			if err != nil {
				return nil, err
			}
		}

		// Fast binary-search helper: are there any updates in (afterExcl, upToIncl]?
		// If afterExcl is nil, checks (-inf, upToIncl]; if upToIncl is nil, checks (afterExcl, +inf).
		hasUpdatesBetween := func(afterExcl, upToIncl *format.Key) bool {
			if len(updates) == 0 {
				return false
			}
			start := 0
			if afterExcl != nil {
				start = sort.Search(len(updates), func(i int) bool {
					return format.Compare(updates[i].treeKey(), *afterExcl) > 0
				})
			}
			if start >= len(updates) {
				return false
			}
			if upToIncl == nil {
				return true
			}
			return format.Compare(updates[start].treeKey(), *upToIncl) <= 0
		}

		var deletedKeys []format.Key
		var reuse *tree.ReusePolicy
		if len(parentEntries) > 0 && hasPublic != nil {
			reuse = &tree.ReusePolicy{
				ParentEntries: parentEntries,
				DirtyRange: func(low, high format.Key) bool {
					idx := sort.Search(len(deletedKeys), func(i int) bool {
						return format.Compare(deletedKeys[i], low) >= 0
					})
					return idx < len(deletedKeys) && format.Compare(deletedKeys[idx], high) <= 0
				},
				ObjectExists: hasPublic,
			}
		}

		pIdx := 0
		var leafTerms []format.Term
		tIdx := 0
		uIdx := 0

		loadNextParentLeaf := func() error {
			entry := parentEntries[pIdx]
			pIdx++
			raw, err := fetchPublic(ctx, entry.Child)
			if err != nil {
				return err
			}
			rec, err := format.DecodeRecord(raw, entry.Child, format.Context{Analyser: format.Analyser, Profile: prof})
			if err != nil {
				return err
			}
			leafTerms = rec.(*format.TermLeaf).Terms
			tIdx = 0
			return nil
		}

		root, err := tree.BuildSplicedStream(ctx, collection, reuse, func(atBoundary bool) (tree.LazyItem, bool, error) {
			for {
				// Can we O(1)-skip parentEntries[pIdx] without reading it from disk?
				if atBoundary && tIdx >= len(leafTerms) && pIdx < len(parentEntries) && hasPublic != nil {
					// First ensure no pending update precedes parentEntries[pIdx].Low!
					if uIdx >= len(updates) || format.Compare(updates[uIdx].treeKey(), parentEntries[pIdx].Low) > 0 {
						var prevHigh *format.Key
						if pIdx > 0 {
							k := parentEntries[pIdx-1].High
							prevHigh = &k
						}
						var upperCheck *format.Key
						if pIdx+1 < len(parentEntries) {
							k := parentEntries[pIdx+1].High
							upperCheck = &k
						}
						if !hasUpdatesBetween(prevHigh, upperCheck) && hasPublic(parentEntries[pIdx].Child) {
							eCopy := parentEntries[pIdx]
							pIdx++
							return tree.LazyItem{SkipEntry: &eCopy}, true, nil
						}
					}
				}

				if tIdx >= len(leafTerms) && pIdx < len(parentEntries) {
					// Only decode parentEntries[pIdx] if we don't have an earlier update waiting,
					// OR even if we do, decoding one boundary leaf (~6 KiB) gives us the merge cursor!
					if uIdx >= len(updates) || format.Compare(updates[uIdx].treeKey(), parentEntries[pIdx].Low) >= 0 {
						if err := loadNextParentLeaf(); err != nil {
							return tree.LazyItem{}, false, err
						}
					}
				}

				inParent := tIdx < len(leafTerms)
				inUpdates := uIdx < len(updates)
				if !inParent && !inUpdates {
					if pIdx < len(parentEntries) {
						if err := loadNextParentLeaf(); err != nil {
							return tree.LazyItem{}, false, err
						}
						continue
					}
					return tree.LazyItem{}, false, nil
				}

				cmpVal := 1
				if inParent && inUpdates {
					cmpVal = format.Compare(leafTerms[tIdx].TreeKey(), updates[uIdx].treeKey())
				} else if inParent {
					cmpVal = -1
				}

				if cmpVal < 0 {
					oldTerm := leafTerms[tIdx]
					tIdx++
					tk := oldTerm.TreeKey()
					sz, err := format.CBORSize(oldTerm)
					if err != nil {
						return tree.LazyItem{}, false, err
					}
					return tree.LazyItem{
						Key:  tk,
						Size: uint32(sz),
						Materialise: func() (tree.Item, error) {
							return collection.TrustedItem(oldTerm)
						},
					}, true, nil
				}

				u := updates[uIdx]
				uIdx++
				var existing []format.DocPosting
				if cmpVal == 0 {
					oldTerm := leafTerms[tIdx]
					tIdx++
					if chunkedTermUnchanged(ctx, fetchPublic, prof, oldTerm, touched, u.additions) {
						tk := oldTerm.TreeKey()
						sz, err := format.CBORSize(oldTerm)
						if err != nil {
							return tree.LazyItem{}, false, err
						}
						return tree.LazyItem{
							Key:  tk,
							Size: uint32(sz),
							Materialise: func() (tree.Item, error) {
								return collection.TrustedItem(oldTerm)
							},
						}, true, nil
					}
					var err error
					existing, err = extractDocPostings(ctx, fetchPublic, prof, oldTerm)
					if err != nil {
						return tree.LazyItem{}, false, err
					}
				}

				newTerm, newSize, err := applyDirtyPostings(ctx, prof, u.field, u.key, existing, touched, u.additions, sink)
				if err != nil {
					return tree.LazyItem{}, false, err
				}
				tk := u.treeKey()
				if newTerm == nil {
					deletedKeys = append(deletedKeys, tk)
					continue
				}
				changed := cmpVal != 0 || !reflect.DeepEqual(*newTerm, func() format.Term {
					if cmpVal == 0 {
						return leafTerms[tIdx-1]
					}
					return format.Term{}
				}())
				termVal := *newTerm
				return tree.LazyItem{
					Key:   tk,
					Dirty: changed,
					Size:  newSize,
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
