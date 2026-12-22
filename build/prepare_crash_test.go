package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/state"
)

func TestPrepareAbruptCrashChild(t *testing.T) {
	dir := os.Getenv("TSURI_PREPARE_CRASH_STORE")
	if dir == "" {
		return
	}
	target, err := strconv.Atoi(os.Getenv("TSURI_PREPARE_CRASH_EVENT"))
	if err != nil || target < 1 {
		t.Fatal("invalid crash boundary", err)
	}
	calls := 0
	store, err := state.Open(dir, os.Getenv("TSURI_PREPARE_CRASH_OUTPUT"), state.WithFaultHook(func(state.Event) error {
		calls++
		if calls == target {
			os.Exit(73)
		}
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	doc := document(t, "a")
	doc.Title = "changed"
	if _, err = Prepare(context.Background(), store, upserts(doc), prepareOptions()); err != nil {
		t.Fatal(err)
	}
	t.Fatal("Prepare did not reach crash boundary", target, calls)
}

func TestPrepareAbruptFailureMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	baseline := prepareStore(t)
	doc := document(t, "a")
	initial := prepareRequired(t, baseline, upserts(doc), prepareOptions())
	commitPrepared(t, baseline, initial)
	var events []state.Event
	tracked, err := state.Open(baseline.Dir(), baseline.OutputDir(), state.WithFaultHook(func(e state.Event) error { events = append(events, e); return nil }))
	if err != nil {
		t.Fatal(err)
	}
	doc.Title = "changed"
	if _, err = Prepare(ctx, tracked, upserts(doc), prepareOptions()); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("Prepare emitted no durability boundaries")
	}
	for i, event := range events {
		t.Run(fmt.Sprintf("%03d-%s-%s", i+1, event.Operation, event.Path), func(t *testing.T) {
			store := prepareStore(t)
			original := document(t, "a")
			initial := prepareRequired(t, store, upserts(original), prepareOptions())
			commitPrepared(t, store, initial)
			parent, err := store.Root(ctx)
			if err != nil || parent == nil {
				t.Fatal("missing parent", err)
			}
			deadline, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			child := exec.CommandContext(deadline, os.Args[0], "-test.run=^TestPrepareAbruptCrashChild$", "-test.count=1")
			child.Env = append(os.Environ(), "TSURI_PREPARE_CRASH_STORE="+store.Dir(), "TSURI_PREPARE_CRASH_OUTPUT="+store.OutputDir(), "TSURI_PREPARE_CRASH_EVENT="+strconv.Itoa(i+1))
			out, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("child missed boundary: %v: %s", err, out)
			}
			reopened, err := state.Open(store.Dir(), store.OutputDir())
			if err != nil {
				t.Fatal(err)
			}
			root, err := reopened.Root(ctx)
			if err != nil || root == nil || root.Digest != parent.Digest {
				t.Fatal("Prepare crash changed committed parent", err)
			}
			journal, err := reopened.Journal(ctx)
			if err != nil || journal != nil {
				t.Fatal("Prepare crash created a journal", err)
			}
			original.Title = "changed"
			p := prepareRequired(t, reopened, upserts(original), prepareOptions())
			requirePreparedRoots(t, reopened, p, []Document{original})
			requireExactPlanDelta(t, p)
			root, err = reopened.Root(ctx)
			if err != nil || root == nil || root.Digest != parent.Digest {
				t.Fatal("Prepare retry changed committed parent", err)
			}
		})
	}
	t.Logf("checked %d abrupt Prepare durability boundaries", len(events))
}
