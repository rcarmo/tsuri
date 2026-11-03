package publishdriver

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func copyObservation(o observation) observation {
	o.beforeOld = slices.Clone(o.beforeOld)
	o.beforeNew = slices.Clone(o.beforeNew)
	o.afterOld = slices.Clone(o.afterOld)
	o.afterNew = slices.Clone(o.afterNew)
	o.unrelatedBefore = slices.Clone(o.unrelatedBefore)
	o.unrelatedAfter = slices.Clone(o.unrelatedAfter)
	o.reachable = slices.Clone(o.reachable)
	o.uploads = slices.Clone(o.uploads)
	o.ops = slices.Clone(o.ops)
	a := map[string]uint32{}
	for k, v := range o.idsBefore {
		a[k] = v
	}
	b := map[string]uint32{}
	for k, v := range o.idsAfter {
		b[k] = v
	}
	o.idsBefore, o.idsAfter = a, b
	return o
}
func TestIncrementalNoOpReviewedMismatches(t *testing.T) {
	repo, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	edit := &world{repo: repo}
	noop := &world{repo: repo}
	t.Cleanup(func() {
		if e := edit.close(); e != nil {
			t.Error(e)
		}
		if e := noop.close(); e != nil {
			t.Error(e)
		}
	})
	for _, step := range []func() error{edit.publishedFixture, func() error { return edit.docContains("a", "obsolete", "replacement") }, edit.unrelated, func() error { return edit.replace("a", "replacement", "obsolete") }, edit.preparePublish, func() error { return edit.absent("a", "obsolete") }, func() error { return edit.present("a", "replacement") }, edit.ids, edit.reused, edit.work} {
		if e := step(); e != nil {
			t.Fatal(e)
		}
	}
	for _, step := range []func() error{noop.checkpointFixture, noop.presentation, noop.prepareSame, noop.nothing, noop.noOpPublish, noop.advanceCheckpoint} {
		if e := step(); e != nil {
			t.Fatal(e)
		}
	}
	cases := []struct {
		name, id string
		noop     bool
		mutate   func(*observation)
		check    func(observation) error
	}{
		{"missing original hit", "A-SC007-001", false, func(o *observation) { o.beforeOld = nil }, checkBefore},
		{"premature replacement", "A-SC007-001", false, func(o *observation) { o.beforeNew = []string{"/a.html"} }, checkBefore},
		{"old term remains", "A-SC007-002", false, func(o *observation) { o.afterOld = []string{"/a.html"} }, checkAbsent},
		{"missing replacement", "A-SC007-003", false, func(o *observation) { o.afterNew = nil }, checkPresent},
		{"changed live ID", "A-SC007-004", false, func(o *observation) { o.idsAfter["a"]++ }, checkIDs},
		{"vacuous leaf routing", "A-SC007-005", false, func(o *observation) { o.leafCount = 1 }, checkReuse},
		{"unobserved publication", "A-SC007-005", false, func(o *observation) { o.ops = nil }, checkReuse},
		{"republished unchanged leaf", "A-SC007-005", false, func(o *observation) { o.ops = append(o.ops, "put "+o.unrelated.Path()) }, checkReuse},
		{"changed stored bytes", "A-SC007-005", false, func(o *observation) { o.unrelatedAfter[0] ^= 1 }, checkReuse},
		{"extra analysis", "A-SC007-006", false, func(o *observation) { o.analysed++ }, checkWork},
		{"missing submitted records", "A-SC007-006", false, func(o *observation) { o.submitted = 1 }, checkWork},
		{"unknown unchanged fingerprints", "A-SC007-006", false, func(o *observation) { o.unchangedFingerprints = 0 }, checkWork},
		{"private no-op delta", "A-SC008-001", true, func(o *observation) { o.private = 1 }, checkNoOpPlan},
		{"no-op byte writes", "A-SC008-001", true, func(o *observation) { o.writtenBytes = 1 }, checkNoOpPlan},
		{"no-op pointer writes", "A-SC008-001", true, func(o *observation) { o.pointerBytes = 1 }, checkNoOpPlan},
		{"no-op object writes", "A-SC008-001", true, func(o *observation) { o.writtenObjects = 1 }, checkNoOpPlan},
		{"no-op source changed", "A-SC008-001", true, func(o *observation) { o.sourceSame = false }, checkNoOpPlan},
		{"no-op receipt", "A-SC008-002", true, func(o *observation) { o.receipt = true }, checkNoOpPublish},
		{"no-op host access", "A-SC008-002", true, func(o *observation) { o.ops = []string{"head"} }, checkNoOpPublish},
		{"no-op publication error", "A-SC008-002", true, func(o *observation) { o.publishError = errors.New("unexpected") }, checkNoOpPublish},
		{"failed application verification advanced", "A-SC008-003", true, func(o *observation) { o.checkpointFailed = false }, checkCheckpoint},
		{"application did not advance", "A-SC008-003", true, func(o *observation) { o.checkpointAdvanced = false }, checkCheckpoint},
		{"unverified retained head", "A-SC008-003", true, func(o *observation) { o.verifiedRetained = false }, checkCheckpoint},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := edit.state
			if tc.noop {
				base = noop.state
			}
			o := copyObservation(base)
			// noOpPublish's actual frozen zero-operation observation precedes application verification.
			if tc.id == "A-SC008-002" {
				if e := checkNoOpPublish(o); e != nil {
					t.Fatal(e)
				}
			}
			tc.mutate(&o)
			if e := tc.check(o); e == nil || !strings.Contains(e.Error(), tc.id) {
				t.Fatalf("want %s, got %v", tc.id, e)
			}
		})
	}
}
