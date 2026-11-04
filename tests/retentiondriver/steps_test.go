package retentiondriver

import "testing"

func TestRetentionScenario(t *testing.T) {
	w := &world{}
	if err := w.protection(); err == nil {
		t.Fatal("accepted missing allocation")
	}
	if err := w.fixture(); err != nil {
		t.Fatal(err)
	}
	if err := w.allocate(); err != nil {
		t.Fatal(err)
	}
	for _, check := range []func() error{w.protection, w.restoration, w.order, w.exhaustion} {
		if err := check(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetentionScenarioRejectsWrongObservations(t *testing.T) {
	for _, mutate := range []func(*world){
		func(w *world) { w.protectedIDs["new"] = 2 },
		func(w *world) { w.mixedIDs["returning"] = 1 },
		func(w *world) { w.mixedIDs["a"] = 7 },
		func(w *world) { w.exhaustedIDs = map[string]uint32{"a": 0} },
	} {
		w := &world{}
		if err := w.fixture(); err != nil {
			t.Fatal(err)
		}
		if err := w.allocate(); err != nil {
			t.Fatal(err)
		}
		mutate(w)
		if w.protection() == nil && w.restoration() == nil && w.order() == nil && w.exhaustion() == nil {
			t.Fatal("accepted incorrect registry observation")
		}
	}
}
