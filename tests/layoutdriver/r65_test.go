package layoutdriver

import (
	"errors"
	"testing"
)

func TestR65WorldRequiresValidatedEvidence(t *testing.T) {
	calls := 0
	w := newR65World(func() error { calls++; return nil }, func() error { return nil })
	if err := w.measure(); err == nil {
		t.Fatal("accepted missing corpus prerequisite")
	}
	for _, step := range []func() error{w.corpus, w.measure, w.identities, w.initialSite, w.mutationInputs, w.generation, w.budgets, w.noop, w.rejectIncomplete} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("validation ran %d times", calls)
	}
	broken := newR65World(func() error { return errors.New("no actual report") }, func() error { return nil })
	if err := broken.corpus(); err == nil {
		t.Fatal("accepted missing evidence")
	}
	if err := broken.measure(); err == nil {
		t.Fatal("continued after failed evidence")
	}
	failedWitness := newR65World(func() error { return nil }, func() error { return errors.New("witness failed") })
	for _, step := range []func() error{failedWitness.corpus, failedWitness.measure, failedWitness.identities, failedWitness.initialSite, failedWitness.mutationInputs, failedWitness.generation, failedWitness.budgets, failedWitness.noop} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if err := failedWitness.rejectIncomplete(); err == nil {
		t.Fatal("accepted failed rejection witness")
	}
}
