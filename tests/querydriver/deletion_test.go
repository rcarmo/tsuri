package querydriver

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// deletionGuardBaseline is synthetic checker input, not a publication observation.
// Actual store/publication proof belongs to the shared SC-009 scenario.
func deletionGuardBaseline(t *testing.T) deletionObservation {
	t.Helper()
	repo, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	v, e := readDeletionVectors(repo)
	if e != nil {
		t.Fatal(e)
	}
	o := deletionObservation{leafCount: 3, soleRows: 2, stagedCount: 1, solePath: "sole", soleKeys: []string{"pad-a", "pad-b"}, newKeys: []string{"marsh"}, candidate: []string{"new"}, released: []string{"sole", "old-term", "old-filter"}, identified: true, removedID: 0, sharedBefore: []uint32{0, 1, 2}, sharedAfter: []uint32{1, 2}, filterBefore: []uint32{0, 1}, filterAfter: []uint32{1}, termOld: "old-term", termNew: "new-term", filterOld: "old-filter", filterNew: "new-filter", requests: v.Requests, actual: map[string]differentialObservation{}, values: v.FilterValuesAfter, wantValues: v.FilterValuesAfter, fragment: "obsolete", resolvedURLs: []string{"/b.html", "/c.html"}, expectedReleased: []string{"old-filter", "old-term", "sole"}, actualPublicReleased: []string{"old-filter", "old-term", "sole"}, retainedOnHost: []string{"old-filter", "old-term", "sole"}}
	for _, q := range v.Requests {
		urls := slices.Clone(q.After)
		if !q.Ordered && q.Sort == nil {
			slices.Sort(urls)
		}
		x := differentialObservation{Total: len(urls), Facets: q.FacetsAfter}
		for _, url := range urls {
			x.Rows = append(x.Rows, differentialRow{URL: url})
		}
		o.actual[q.ID] = x
	}
	return o
}
func cloneDeletionGuard(t *testing.T, o deletionObservation) deletionObservation {
	// Fields are unexported: clone the slice/map owners explicitly.
	t.Helper()
	o.soleKeys = slices.Clone(o.soleKeys)
	o.newKeys = slices.Clone(o.newKeys)
	o.candidate = slices.Clone(o.candidate)
	o.released = slices.Clone(o.released)
	o.stagedInvalid = slices.Clone(o.stagedInvalid)
	o.sharedBefore = slices.Clone(o.sharedBefore)
	o.sharedAfter = slices.Clone(o.sharedAfter)
	o.filterBefore = slices.Clone(o.filterBefore)
	o.filterAfter = slices.Clone(o.filterAfter)
	o.fetches = slices.Clone(o.fetches)
	o.resolvedURLs = slices.Clone(o.resolvedURLs)
	o.expectedReleased = slices.Clone(o.expectedReleased)
	o.actualPublicReleased = slices.Clone(o.actualPublicReleased)
	o.retainedOnHost = slices.Clone(o.retainedOnHost)
	var owner struct {
		Actual map[string]differentialObservation
		Values map[string]map[string]int
	}
	b, e := json.Marshal(struct {
		Actual map[string]differentialObservation
		Values map[string]map[string]int
	}{o.actual, o.values})
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &owner); e != nil {
		t.Fatal(e)
	}
	o.actual = owner.Actual
	o.values = owner.Values
	return o
}
func TestDeletionReviewedMismatches(t *testing.T) {
	base := deletionGuardBaseline(t)
	checks := []func(deletionObservation) error{checkSoleDeletion, checkDeletionStaging, checkSharedDeletion, checkDeletionQueries, checkDeletedFragment, checkPrivateRelease}
	for _, check := range checks {
		if e := check(base); e != nil {
			t.Fatal(e)
		}
	}
	cases := []struct {
		name, id string
		mutate   func(*deletionObservation)
		check    func(deletionObservation) error
	}{
		{"one-leaf fixture", "A-SC009-001", func(o *deletionObservation) { o.leafCount = 1 }, checkSoleDeletion},
		{"old descriptor retained", "A-SC009-001", func(o *deletionObservation) { o.candidate = append(o.candidate, o.solePath) }, checkSoleDeletion},
		{"old row retained", "A-SC009-001", func(o *deletionObservation) { o.newKeys = append(o.newKeys, o.soleKeys[0]) }, checkSoleDeletion},
		{"empty staged leaf", "A-SC009-002", func(o *deletionObservation) { o.stagedInvalid = []string{"empty"} }, checkDeletionStaging},
		{"missing staging observation", "A-SC009-002", func(o *deletionObservation) { o.stagedCount = 0 }, checkDeletionStaging},
		{"removed shared posting", "A-SC009-003", func(o *deletionObservation) { o.sharedAfter = append(o.sharedAfter, o.removedID) }, checkSharedDeletion},
		{"unreleased shared filter", "A-SC009-003", func(o *deletionObservation) { o.released = []string{o.solePath, o.termOld} }, checkSharedDeletion},
		{"lost surviving member", "A-SC009-003", func(o *deletionObservation) { o.sharedAfter = o.sharedAfter[:1] }, checkSharedDeletion},
		{"missing source identification", "A-SC009-003", func(o *deletionObservation) { o.identified = false }, checkSharedDeletion},
		{"wrong query URL", "A-SC009-004", func(o *deletionObservation) { x := o.actual["D03"]; x.Rows[0].URL = "/a.html"; o.actual["D03"] = x }, checkDeletionQueries},
		{"wrong query total", "A-SC009-004", func(o *deletionObservation) { x := o.actual["D01"]; x.Total++; o.actual["D01"] = x }, checkDeletionQueries},
		{"wrong facets", "A-SC009-004", func(o *deletionObservation) { x := o.actual["D06"]; x.Facets["tag"]["birds"]++; o.actual["D06"] = x }, checkDeletionQueries},
		{"wrong live values", "A-SC009-004", func(o *deletionObservation) { o.values["tag"]["birds"]++ }, checkDeletionQueries},
		{"obsolete fragment fetched", "A-SC009-005", func(o *deletionObservation) { o.fetches = append(o.fetches, o.fragment) }, checkDeletedFragment},
		{"no resolved results", "A-SC009-005", func(o *deletionObservation) { o.resolvedURLs = nil }, checkDeletedFragment},
		{"missing private release", "A-SC009-006", func(o *deletionObservation) { o.actualPublicReleased = o.actualPublicReleased[1:] }, checkPrivateRelease},
		{"publication deleted old object", "A-SC009-006", func(o *deletionObservation) { o.retainedOnHost = o.retainedOnHost[1:] }, checkPrivateRelease},
		{"publicly reachable release", "A-SC009-006", func(o *deletionObservation) { o.candidate = append(o.candidate, o.actualPublicReleased[0]) }, checkPrivateRelease},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := cloneDeletionGuard(t, base)
			tc.mutate(&o)
			if e := tc.check(o); e == nil || !strings.Contains(e.Error(), tc.id) {
				t.Fatalf("want %s, got %v", tc.id, e)
			}
		})
	}
}
