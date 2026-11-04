package layoutdriver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func event(action, test string) string {
	raw, _ := json.Marshal(map[string]string{"Action": action, "Package": "gitea.local/rcarmo/tsuri/tree", "Test": test})
	return string(raw) + "\n"
}

func TestNativeExecutionAdmission(t *testing.T) {
	good := event("start", "") + event("run", "TestAlpha") + event("run", "TestAlpha/child") + event("pass", "TestAlpha/child") + event("pass", "TestAlpha") + event("run", "TestBeta") + event("pass", "TestBeta") + event("pass", "")
	if err := checkNativeExecution("./tree", []string{"TestAlpha", "TestBeta"}, []byte(good)); err != nil {
		t.Fatal(err)
	}
	// A subtest name may itself contain slashes without intermediate events.
	slashed := strings.ReplaceAll(good, "TestAlpha/child", "TestAlpha/role1/level0")
	if err := checkNativeExecution("./tree", []string{"TestAlpha", "TestBeta"}, []byte(slashed)); err != nil {
		t.Fatal("valid slash-containing subtest rejected:", err)
	}
	for name, raw := range map[string]string{
		"missing":          strings.Replace(good, event("pass", "TestBeta"), "", 1),
		"skipped":          strings.Replace(good, event("pass", "TestBeta"), event("skip", "TestBeta"), 1),
		"failed child":     strings.Replace(good, event("pass", "TestAlpha/child"), event("fail", "TestAlpha/child"), 1),
		"unfinished child": strings.Replace(good, event("pass", "TestAlpha/child"), "", 1),
		"orphan child":     strings.Replace(good, event("run", "TestAlpha/child"), event("run", "TestOther/child"), 1),
		"late output":      strings.Replace(good, event("pass", "TestAlpha"), event("pass", "TestAlpha")+event("output", "TestAlpha"), 1),
		"duplicate":        strings.Replace(good, event("pass", "TestAlpha"), event("pass", "TestAlpha")+event("pass", "TestAlpha"), 1),
		"package missing":  strings.TrimSuffix(good, event("pass", "")),
		"early package":    event("pass", "") + good,
		"unexpected":       strings.Replace(good, "TestBeta", "TestOther", -1),
		"wrong package":    strings.ReplaceAll(good, "/tree", "/publish"),
		"malformed":        good + "not json\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkNativeExecution("./tree", []string{"TestAlpha", "TestBeta"}, []byte(raw)); err == nil {
				t.Fatal("accepted incomplete or unexpected execution")
			}
		})
	}
}

func TestLayoutWorldRequiresObservedExecutions(t *testing.T) {
	calls := map[string]int{}
	w := newWorld(func(pkg string, tests []string) error {
		for _, test := range tests {
			calls[pkg+"/"+test]++
		}
		return nil
	})
	if err := w.generationVerified(); err == nil {
		t.Fatal("accepted out-of-order generation")
	}
	for _, step := range []func() error{w.roleFixtures, w.transitionEdits, w.rootsAndBytes, w.exactDeltas, w.retainedRoots, w.noopHead, w.generationVerified, w.boundaryFixtures, w.editWindows, w.reviewedCuts, w.shape, w.editBound, w.unreadMiddle, w.rootDiff} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"./tree/TestSC070AllRoleClosureTransitions", "./publish/TestSC070FullGenerationTransitions", "./publish/TestPublicationNoOpAndStoredCandidateBinding", "./tree/TestSC071ThousandEdits", "./tree/TestSC071SeparateWindowsSkipMiddle", "./tree/TestSC070IndependentCuts"} {
		if calls[name] != 1 {
			t.Fatalf("expected one observed execution for %s, got %d", name, calls[name])
		}
	}
	broken := newWorld(func(pkg string, tests []string) error { return fmt.Errorf("test process failed") })
	if err := broken.roleFixtures(); err == nil {
		t.Fatal("ignored execution failure")
	}
	if err := broken.transitionEdits(); err == nil {
		t.Fatal("continued after failed prerequisite")
	}
}

func TestSparseWorldRequiresObservedExecutions(t *testing.T) {
	calls := map[string]int{}
	w := newWorld(func(pkg string, tests []string) error {
		for _, name := range tests {
			calls[pkg+"/"+name]++
		}
		return nil
	})
	if err := w.sparseReads(); err == nil {
		t.Fatal("accepted missing sparse fixture")
	}
	for _, step := range []func() error{w.sparseFixture, w.sparsePrepare, w.sparseReads, w.sparseRoutes, w.sparseDelta, w.sparseForgeries, w.sparseConflicts} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"./publish/TestSC073SparsePublishedGeneration", "./build/TestPrepareBoundScenarios", "./publish/TestPrivateRejectsCanonicalForgeries", "./publish/TestPublicRejectsCanonicalForgeries", "./publish/TestCheckPlanRejectsDeltaForgeries", "./publish/TestCheckPlanInputAndSnapshotFailures", "./build/TestPrepareConfigurationRebuild"} {
		if calls[name] != 1 {
			t.Fatalf("expected one observed execution for %s, got %d", name, calls[name])
		}
	}
	broken := newWorld(func(string, []string) error { return fmt.Errorf("test process failed") })
	if err := broken.sparseFixture(); err == nil {
		t.Fatal("ignored execution failure")
	}
	if err := broken.sparseReads(); err == nil {
		t.Fatal("continued after failed execution")
	}
}

func TestDurabilityWorldRequiresObservedExecutions(t *testing.T) {
	calls := map[string]int{}
	w := newWorld(func(pkg string, tests []string) error {
		for _, name := range tests {
			calls[pkg+"/"+name]++
		}
		return nil
	})
	if err := w.durableResolve(); err == nil {
		t.Fatal("accepted missing fault matrices")
	}
	for _, step := range []func() error{w.durableFixtures, w.durableInterrupt, w.durableResolve, w.durableVisible, w.durableGC, w.durableDry} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"./build/TestPrepareAbruptFailureMatrix", "./state/TestStoreAbruptCommitCrashMatrix", "./publish/TestPublicationAbruptFailureMatrix", "./publish/TestGCAbruptFailureMatrix", "./publish/TestNativeVisibleFailureAndRollback"} {
		if calls[name] != 1 {
			t.Fatalf("expected one observed execution for %s, got %d", name, calls[name])
		}
	}
	broken := newWorld(func(string, []string) error { return fmt.Errorf("test process failed") })
	if err := broken.durableInterrupt(); err == nil {
		t.Fatal("ignored execution failure")
	}
	if err := broken.durableResolve(); err == nil {
		t.Fatal("continued after failed execution")
	}
}
