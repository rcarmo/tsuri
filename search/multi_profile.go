package search

import (
	"context"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
)

type profileSubState struct {
	order         int
	name          string
	sub           *QueryCursor
	profileLoad   *recordCursor
	profileLoaded bool
}

type multiProfileState struct {
	profiles      []string
	subs          []*profileSubState
	merged        bool
	mergedWinners []mergedWinner
	total         int
	facets        map[string]map[string]int
}

type mergedWinner struct {
	subIdx int
	doc    rankedDocument
}

func effectiveProfiles(r Request) ([]string, bool, error) {
	valid := func(s string) bool { return s != "" && !strings.ContainsRune(s, 0) }
	if len(r.Profiles) == 0 {
		return []string{r.Profile}, false, nil
	}
	var unique []string
	seen := map[string]bool{}
	for _, p := range r.Profiles {
		if !valid(p) {
			return nil, false, failure("head.json", format.CodeInvalid, "invalid profile name in Profiles")
		}
		if !seen[p] {
			seen[p] = true
			unique = append(unique, strings.Clone(p))
		}
	}
	if r.Profile != "" && !seen[r.Profile] {
		return nil, false, failure("head.json", format.CodeInvalid, "Profile conflicts with Profiles")
	}
	if len(unique) == 1 {
		return unique, false, nil
	}
	return unique, true, nil
}

func (c *QueryCursor) initMultiProfile() {
	m := &multiProfileState{profiles: c.request.Profiles}
	c.q = c.e.startRequest()

	// Each sub-query selects up to offset + limit candidates so global slicing [offset : offset+limit] is exact.
	subLimit := 0
	hasPage := c.request.Page != nil
	if hasPage {
		subLimit = c.request.Page.Offset + c.request.Page.Limit
	}

	for idx, profName := range c.request.Profiles {
		subReq := c.request
		subReq.Profile = profName
		subReq.Profiles = nil
		if hasPage {
			subReq.Page = &Page{Offset: 0, Limit: subLimit}
		}
		sub := &QueryCursor{
			e:       c.e,
			parent:  c,
			q:       c.q,
			request: subReq,
		}
		ps := &profileSubState{order: idx, name: profName, sub: sub}
		for _, pref := range c.e.manifest.Profiles {
			if pref.Name == profName {
				sub.profileRef = pref
				break
			}
		}
		if sub.profileRef.Name == "" {
			ps.profileLoaded = true
			sub.profileReady = true
			sub.beginMatching()
		} else {
			pCopy := sub.profileRef
			ps.profileLoad = c.q.parallelRecordCursor(pCopy.Index, format.Context{Analyser: format.Analyser, Profile: pCopy.Name}, func(rec format.Record) error {
				pi, ok := rec.(*format.ProfileIndex)
				if !ok {
					return failure(pCopy.Index.Path(), format.CodeKind, "expected profile index")
				}
				if pi.Ranking != c.e.manifest.Ranking || pi.Documents != pCopy.Documents {
					return failure(pCopy.Index.Path(), CodeInconsistent, "profile index differs from manifest")
				}
				return nil
			})
		}
		m.subs = append(m.subs, ps)
	}
	c.multi = m
}

func (c *QueryCursor) stepMultiProfile(ctx context.Context) (QueryStep, error) {
	m := c.multi

	// 1. Load all requested ProfileIndex objects in parallel!
	allLoaded := true
	byPath := map[string]*batchWaiter{}
	for _, ps := range m.subs {
		if ps.profileLoaded {
			continue
		}
		step, err := ps.profileLoad.Next(ctx)
		if err != nil {
			return c.fail(err)
		}
		if step.Need != nil {
			allLoaded = false
			rc := ps.profileLoad
			c.addDeduplicatedNeed(byPath, *step.Need, rc.Supply)
			continue
		}
		pi := step.Record.(*format.ProfileIndex)
		ps.sub.profile = *pi
		ps.sub.pages = c.e.pagesFor(ps.sub.profileRef.Index.Digest, pi)
		ps.profileLoad.close()
		ps.profileLoad = nil
		ps.profileLoaded = true
		ps.sub.profileReady = true
		ps.sub.beginMatching()
	}
	if len(c.batchNeeds) > 0 {
		return c.pendingStep(), nil
	}
	if !allLoaded {
		return c.fail(failure("head.json", CodeInconsistent, "incomplete multi-profile load"))
	}

	// 2. Step all sub-queries through matching and selection in parallel!
	if !m.merged {
		for _, ps := range m.subs {
			sub := ps.sub
			if !sub.matchersStarted {
				if err := sub.startAllMatchers(ctx); err != nil {
					return c.fail(err)
				}
			}
		}
		for {
			byPath = map[string]*batchWaiter{}
			anyMatching := false
			for _, ps := range m.subs {
				sub := ps.sub
				if len(sub.activeMatchers) == 0 {
					continue
				}
				kept := sub.activeMatchers[:0]
				for _, am := range sub.activeMatchers {
					if err := c.guard(ctx); err != nil {
						return c.fail(err)
					}
					step, err := am.matcher.Next(ctx)
					if err != nil {
						return c.fail(err)
					}
					if step.Need != nil {
						anyMatching = true
						mt := am.matcher
						c.addDeduplicatedNeed(byPath, *step.Need, mt.Supply)
						if c.e.cacheLimit() > 0 {
							var activeRt *routeCursor
							if mt.postings != nil {
								activeRt = mt.postings
							} else if mt.terms != nil {
								activeRt = mt.terms
							}
							if activeRt != nil {
								if err := activeRt.prefetchSiblingLeaves(ctx, 7, func(pn Need, psup batchSupplyFunc) {
									c.addDeduplicatedNeed(byPath, pn, psup)
								}); err != nil {
									return c.fail(err)
								}
							}
						}
						kept = append(kept, am)
						continue
					}
					sub.matches[am.clause][am.field] = step.Units
				}
				sub.activeMatchers = kept
			}
			if len(c.batchNeeds) > 0 {
				return c.pendingStep(), nil
			}
			if !anyMatching {
				spawnedAny := false
				for _, ps := range m.subs {
					sp, err := ps.sub.spawnAutoPrefixFallbacks(ctx)
					if err != nil {
						return c.fail(err)
					}
					if sp {
						spawnedAny = true
					}
				}
				if !spawnedAny {
					break
				}
			}
		}

		// Selection across all profiles in parallel!
		for _, ps := range m.subs {
			sub := ps.sub
			if sub.selection == nil {
				ids, err := sub.matchingIDs(ctx)
				if err != nil {
					return c.fail(err)
				}
				sub.selection = newSelection(sub, ids)
			}
		}
		for {
			byPath = map[string]*batchWaiter{}
			allSelected := true
			for _, ps := range m.subs {
				sub := ps.sub
				if sub.selection.phase >= 3 {
					continue
				}
				step, err := sub.selection.Next(ctx)
				if err != nil {
					return c.fail(err)
				}
				if step.Need != nil {
					allSelected = false
					sel := sub.selection
					c.addDeduplicatedNeed(byPath, *step.Need, sel.Supply)
				}
			}
			if len(c.batchNeeds) > 0 {
				return c.pendingStep(), nil
			}
			if allSelected {
				break
			}
		}

		// 3. Normalise per-profile scores, merge candidates, facets and totals!
		hasText := len(parseQuery(c.request.Text, m.subs[0].name)) > 0 || strings.TrimSpace(c.request.Text) != ""
		var sortType *uint8
		var allCandidates []mergedWinner
		for subIdx, ps := range m.subs {
			sub := ps.sub
			sel := sub.selection
			m.total += len(sel.ids)
			if sel.facets != nil {
				if m.facets == nil {
					m.facets = map[string]map[string]int{}
				}
				for fld, vals := range sel.facets {
					if m.facets[fld] == nil {
						m.facets[fld] = map[string]int{}
					}
					for val, cnt := range vals {
						m.facets[fld][val] += cnt
					}
				}
			}
			if c.request.Sort != nil && sel.sortRoot != nil {
				t := sel.sortRoot.Type
				if sortType != nil && *sortType != t {
					return c.fail(failure(sub.profileRef.Index.Path(), CodeInconsistent, "sort type differs across profiles"))
				}
				sortType = &t
			}
			maxSc := sel.maxScore
			for _, d := range sel.selected {
				d.profileOrder = ps.order
				if hasText && maxSc > 0 {
					d.score = d.score / maxSc
				}
				allCandidates = append(allCandidates, mergedWinner{subIdx: subIdx, doc: d})
			}
		}

		betterMerged := func(a, b mergedWinner) bool {
			if c.request.Sort == nil {
				return betterDocument(a.doc, b.doc)
			}
			if a.doc.present != b.doc.present {
				return a.doc.present
			}
			if a.doc.present && sortType != nil {
				cmp := 0
				if *sortType == 0 {
					if a.doc.number < b.doc.number {
						cmp = -1
					} else if a.doc.number > b.doc.number {
						cmp = 1
					}
				} else {
					cmp = strings.Compare(a.doc.text, b.doc.text)
				}
				if cmp != 0 {
					if c.request.Sort.Descending {
						return cmp > 0
					}
					return cmp < 0
				}
			}
			return betterTieBreak(a.doc, b.doc)
		}
		slices.SortFunc(allCandidates, func(a, b mergedWinner) int {
			if betterMerged(a, b) {
				return -1
			}
			if betterMerged(b, a) {
				return 1
			}
			return 0
		})

		if page := c.request.Page; page != nil {
			off := min(len(allCandidates), page.Offset)
			lim := min(len(allCandidates)-off, page.Limit)
			allCandidates = allCandidates[off : off+lim]
		}
		m.mergedWinners = allCandidates

		// Assign only winning candidates back to each sub-query so posJobs fetches minimal chunks!
		winnersBySub := make([][]rankedDocument, len(m.subs))
		for _, w := range allCandidates {
			winnersBySub[w.subIdx] = append(winnersBySub[w.subIdx], w.doc)
		}
		for subIdx, ps := range m.subs {
			sub := ps.sub
			sub.request.Page = nil
			sub.selection.selected = winnersBySub[subIdx]
			if err := sub.preparePositionJobs(ctx); err != nil {
				return c.fail(err)
			}
		}
		m.merged = true
	}

	// 4. Resolve lazy summary positions across all winning profiles in parallel!
	for {
		byPath = map[string]*batchWaiter{}
		allPosDone := true
		for _, ps := range m.subs {
			sub := ps.sub
			if sub.posReady {
				continue
			}
			subDone := true
			for i := range sub.posJobs {
				job := &sub.posJobs[i]
				if job.done {
					continue
				}
				for {
					rStep, rErr := job.route.Next(ctx)
					if rErr != nil {
						return c.fail(rErr)
					}
					if rStep.Need != nil {
						subDone = false
						allPosDone = false
						rt := job.route
						c.addDeduplicatedNeed(byPath, *rStep.Need, rt.Supply)
						if c.e.cacheLimit() > 0 {
							if err := rt.prefetchSiblingLeaves(ctx, 7, func(pn Need, psup batchSupplyFunc) {
								c.addDeduplicatedNeed(byPath, pn, psup)
							}); err != nil {
								return c.fail(err)
							}
						}
						break
					}
					if rStep.Done {
						for _, id := range job.ids {
							if !job.seen[id] {
								return c.fail(failure(sub.profileRef.Index.Path(), CodeInconsistent, "missing posting for summary document"))
							}
						}
						job.route = nil
						job.done = true
						break
					}
					if err := sub.consumePositionChunk(ctx, job, rStep.Descriptor.Path(), rStep.Leaf.(*format.PostingChunk)); err != nil {
						return c.fail(err)
					}
				}
			}
			if subDone {
				sub.posReady = true
			}
		}
		if len(c.batchNeeds) > 0 {
			return c.pendingStep(), nil
		}
		if allPosDone {
			break
		}
	}

	// 5. Materialise each sub-query's winning results and assemble in global merged order!
	subResults := make([]map[uint32]Result, len(m.subs))
	for subIdx, ps := range m.subs {
		sub := ps.sub
		if len(sub.selection.selected) == 0 {
			continue
		}
		resp, err := sub.materialise(ctx, sub.selection.ids, sub.selection.selected, nil)
		if err != nil {
			return c.fail(err)
		}
		byID := make(map[uint32]Result, len(resp.Results))
		for _, r := range resp.Results {
			byID[r.DocID] = r
		}
		subResults[subIdx] = byID
	}

	out := Response{Total: m.total, Facets: m.facets}
	if len(m.mergedWinners) > 0 {
		out.Results = make([]Result, len(m.mergedWinners))
		for i, w := range m.mergedWinners {
			res := subResults[w.subIdx][w.doc.id]
			res.Score = w.doc.score
			out.Results[i] = res
		}
	}
	if err := c.guard(ctx); err != nil {
		return c.fail(err)
	}
	if err := c.q.finish(ctx); err != nil {
		return c.fail(err)
	}
	c.release()
	return QueryStep{Done: true, Response: out}, nil
}
