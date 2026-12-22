package dirlock

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProcessMutualExclusionAndCleanup(t *testing.T) {
	pathA := t.TempDir()
	pathB := t.TempDir()

	unlockB, err := Process(context.Background(), pathB)
	if err != nil {
		t.Fatalf("acquire pathB: %v", err)
	}

	var active atomic.Int32
	var maxActive atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, err := Process(context.Background(), pathA)
			if err != nil {
				t.Errorf("acquire pathA: %v", err)
				return
			}
			now := active.Add(1)
			for {
				prev := maxActive.Load()
				if now <= prev || maxActive.CompareAndSwap(prev, now) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			active.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	unlockB()

	if got := maxActive.Load(); got != 1 {
		t.Fatalf("concurrent holders on same path = %d, want 1", got)
	}
	processLocks.Lock()
	remaining := len(processLocks.entries)
	processLocks.Unlock()
	if remaining != 0 {
		t.Fatalf("leaked %d process lock entries", remaining)
	}
}

func TestProcessContextCancellation(t *testing.T) {
	path := t.TempDir()
	unlock, err := Process(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	if _, err := Process(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	unlock()

	unlock2, err := Process(context.Background(), path)
	if err != nil {
		t.Fatalf("reacquire after cancelled waiter: %v", err)
	}
	unlock2()

	processLocks.Lock()
	_, exists := processLocks.entries[path]
	processLocks.Unlock()
	if exists {
		t.Fatal("lock entry retained after release")
	}
}

func TestOSFlockContentionAndStaleProcessRelease(t *testing.T) {
	if os.Getenv("GO_WANT_DIRLOCK_HELPER") == "1" {
		dir := os.Getenv("GO_DIRLOCK_TARGET")
		f, err := os.Open(dir)
		if err != nil {
			os.Exit(2)
		}
		if _, err := OS(context.Background(), f); err != nil {
			os.Exit(3)
		}
		_, _ = os.Stdout.WriteString("locked\n")
		// Exit without calling unlock or closing f: the kernel must release the flock.
		os.Exit(0)
	}

	dir := t.TempDir()
	f1, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f1.Close()
	f2, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()

	unlock1, err := OS(context.Background(), f1)
	if err != nil {
		t.Fatal(err)
	}
	shortCtx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if _, err := OS(shortCtx, f2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected second descriptor to time out while locked, got %v", err)
	}
	unlock1()

	unlock2, err := OS(context.Background(), f2)
	if err != nil {
		t.Fatalf("acquire after unlock: %v", err)
	}
	unlock2()

	cmd := exec.Command(os.Args[0], "-test.run=^TestOSFlockContentionAndStaleProcessRelease$")
	cmd.Env = append(os.Environ(), "GO_WANT_DIRLOCK_HELPER=1", "GO_DIRLOCK_TARGET="+dir)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper process failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "locked") {
		t.Fatalf("helper did not acquire lock: %q", stdout.String())
	}

	reclaimCtx, reclaimCancel := context.WithTimeout(context.Background(), time.Second)
	defer reclaimCancel()
	unlock3, err := OS(reclaimCtx, f1)
	if err != nil {
		t.Fatalf("reclaim lock after abrupt holder exit: %v", err)
	}
	unlock3()
}
