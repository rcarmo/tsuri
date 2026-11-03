package querydriver

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func cloneRetentionObservation(o retentionObservation) retentionObservation {
	o.oldURLs = slices.Clone(o.oldURLs)
	o.oldFetch = slices.Clone(o.oldFetch)
	o.removed = slices.Clone(o.removed)
	o.puts = slices.Clone(o.puts)
	o.uploads = slices.Clone(o.uploads)
	o.newReach = slices.Clone(o.newReach)
	o.newFetch = slices.Clone(o.newFetch)
	o.refreshedURLs = slices.Clone(o.refreshedURLs)
	o.refreshLog = slices.Clone(o.refreshLog)
	o.staleFetch = slices.Clone(o.staleFetch)
	o.wantHost = slices.Clone(o.wantHost)
	o.wantPrivate = slices.Clone(o.wantPrivate)
	o.current = slices.Clone(o.current)
	if o.plan != nil {
		p := *o.plan
		p.HostPaths = slices.Clone(p.HostPaths)
		p.PrivatePaths = slices.Clone(p.PrivatePaths)
		p.Retained = slices.Clone(p.Retained)
		p.Expired = slices.Clone(p.Expired)
		o.plan = &p
	}
	return o
}
func TestRetentionReviewedMismatches(t *testing.T) {
	repo, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	w := &retentionWorld{repo: repo}
	t.Cleanup(func() {
		if e := w.close(); e != nil {
			t.Error(e)
		}
	})
	for _, step := range []func() error{w.pinned, w.remove, w.lazy, w.retained, w.newTab, w.expires, w.refreshes, w.gc} {
		if e := step(); e != nil {
			t.Fatal(e)
		}
	}
	checks := []func(retentionObservation) error{checkRetained, checkNewSnapshot, checkRefresh, checkGCWorklists}
	for _, check := range checks {
		if e := check(w.observation); e != nil {
			t.Fatal(e)
		}
	}
	cases := []struct {
		name, id string
		mutate   func(*retentionObservation)
		check    func(retentionObservation) error
	}{
		{"missing old hit", "A-SC010-001", func(o *retentionObservation) { o.oldURLs = nil }, checkRetained},
		{"warm leaf only", "A-SC010-001", func(o *retentionObservation) { o.oldFetch = []string{o.removed[1]} }, checkRetained},
		{"republished fragment", "A-SC010-001", func(o *retentionObservation) { o.uploads = append(o.uploads, o.removed[1]) }, checkRetained},
		{"unlisted retained write", "A-SC010-001", func(o *retentionObservation) { o.puts = append(o.puts, o.removed[0]) }, checkRetained},
		{"new hit", "A-SC010-002", func(o *retentionObservation) { o.newTotal = 1 }, checkNewSnapshot},
		{"new closure retains old leaf", "A-SC010-002", func(o *retentionObservation) { o.newReach = append(o.newReach, o.removed[0]) }, checkNewSnapshot},
		{"new query fetches old fragment", "A-SC010-002", func(o *retentionObservation) { o.newFetch = append(o.newFetch, o.removed[1]) }, checkNewSnapshot},
		{"metadata order", "A-SC010-003", func(o *retentionObservation) { o.refreshLog[0], o.refreshLog[1] = o.refreshLog[1], o.refreshLog[0] }, checkRefresh},
		{"old live set", "A-SC010-003", func(o *retentionObservation) { o.refreshedURLs = append(o.refreshedURLs, "/a.html") }, checkRefresh},
		{"accepted stale reference", "A-SC010-003", func(o *retentionObservation) { o.staleCode = "" }, checkRefresh},
		{"stale reference fetched", "A-SC010-003", func(o *retentionObservation) { o.staleFetch = []string{o.removed[1]} }, checkRefresh},
		{"missing host deletion", "A-SC010-004", func(o *retentionObservation) { o.plan.HostPaths = o.plan.HostPaths[1:] }, checkGCWorklists},
		{"extra private deletion", "A-SC010-004", func(o *retentionObservation) {
			o.plan.PrivatePaths = append(o.plan.PrivatePaths, "objects/unrelated.cbor.gz")
		}, checkGCWorklists},
		{"lost retained revision", "A-SC010-004", func(o *retentionObservation) { o.plan.Retained = nil }, checkGCWorklists},
		{"planning changed bytes", "A-SC010-004", func(o *retentionObservation) { o.unchanged = false }, checkGCWorklists},
		{"current object deletion", "A-SC010-004", func(o *retentionObservation) {
			o.plan.HostPaths = append(o.plan.HostPaths, o.current[0])
			o.wantHost = slices.Clone(o.plan.HostPaths)
		}, checkGCWorklists},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := cloneRetentionObservation(w.observation)
			tc.mutate(&o)
			if e := tc.check(o); e == nil || !strings.Contains(e.Error(), tc.id) {
				t.Fatalf("want %s, got %v", tc.id, e)
			}
		})
	}
}
