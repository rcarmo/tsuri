package publish

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/state"
)

type gcCrashHost struct {
	*LocalHost
	count, target int
}

func (h *gcCrashHost) Delete(ctx context.Context, name string) error {
	if e := h.LocalHost.Delete(ctx, name); e != nil {
		return e
	}
	h.count++
	if h.count == h.target {
		os.Exit(73)
	}
	return nil
}
func TestGCCrashChild(t *testing.T) {
	private := os.Getenv("TSURI_GC_CRASH_STORE")
	if private == "" {
		return
	}
	ctx := context.Background()
	target, e := strconv.Atoi(os.Getenv("TSURI_GC_CRASH_EVENT"))
	if e != nil {
		t.Fatal(e)
	}
	index := 0
	s, e := state.Open(private, os.Getenv("TSURI_GC_CRASH_PUBLIC"), state.WithFaultHook(func(state.Event) error {
		index++
		if index == target {
			os.Exit(73)
		}
		return nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	host, e := NewLocalHost(ctx, s.OutputDir(), LocalHostOptions{})
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	hostTarget, e := strconv.Atoi(os.Getenv("TSURI_GC_CRASH_HOST"))
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, s, &gcCrashHost{LocalHost: host, target: hostTarget}, p); e != nil {
		t.Fatal(e)
	}
	t.Fatal("GC crash boundary was not reached")
}
func TestGCAbruptFailureMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, h, _, _, _, _ := gcFixture(t)
	p, e := PlanGC(ctx, s, gcOptions())
	if e != nil {
		t.Fatal(e)
	}
	events := []state.Event{}
	tracked, e := state.Open(s.Dir(), s.OutputDir(), state.WithFaultHook(func(event state.Event) error { events = append(events, event); return nil }))
	if e != nil {
		t.Fatal(e)
	}
	if e = CollectGarbage(ctx, tracked, h, p); e != nil {
		t.Fatal(e)
	}
	cases := make([]struct {
		name        string
		event, host int
	}, 0, len(events)+2)
	for i, event := range events {
		cases = append(cases, struct {
			name        string
			event, host int
		}{fmt.Sprintf("%03d-%s-%s", i, event.Operation, event.Path), i + 1, -1})
	}
	for _, n := range []int{1, len(p.HostPaths)} {
		cases = append(cases, struct {
			name        string
			event, host int
		}{fmt.Sprintf("host-%d", n), -1, n})
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			s, h, _, second, _, _ := gcFixture(t)
			p, e := PlanGC(ctx, s, gcOptions())
			if e != nil {
				t.Fatal(e)
			}
			childCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			child := exec.CommandContext(childCtx, executable, "-test.run=^TestGCCrashChild$", "-test.count=1")
			child.Env = append(os.Environ(), "TSURI_GC_CRASH_STORE="+s.Dir(), "TSURI_GC_CRASH_PUBLIC="+s.OutputDir(), "TSURI_GC_CRASH_EVENT="+strconv.Itoa(test.event), "TSURI_GC_CRASH_HOST="+strconv.Itoa(test.host))
			output, e := child.CombinedOutput()
			exit, ok := e.(*exec.ExitError)
			if !ok || exit.ExitCode() != 73 {
				t.Fatalf("GC child did not crash: %v %s", e, output)
			}
			if e = CollectGarbage(ctx, s, h, gcClone(t, p)); e != nil {
				t.Fatal("abrupt same-plan retry", e)
			}
			root, e := s.Root(ctx)
			if e != nil || root.Pointer.Manifest != second.Pointer.Manifest || len(root.Pointer.Retained) != 1 {
				t.Fatal("mixed GC outcome", root, e)
			}
			gcPublicClosure(t, s, root.Pointer.Manifest)
		})
	}
	t.Logf("checked %d abrupt GC boundaries", len(cases))
}
