package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestStoreCommitCrashHelper(t *testing.T) {
	raw := os.Getenv("TSURI_TEST_CRASH_STEP")
	if raw == "" {
		return
	}
	step, e := strconv.Atoi(raw)
	if e != nil || step < 0 {
		t.Fatal("invalid crash step")
	}
	count := 0
	s, e := Open(os.Getenv("TSURI_TEST_CRASH_DIR"), os.Getenv("TSURI_TEST_CRASH_OUTPUT"), WithFaultHook(func(Event) error {
		if count == step {
			os.Exit(47)
		}
		count++
		return nil
	}))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *Locked) error {
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		r := receiptFor(*j)
		if e = tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	}); e != nil {
		t.Fatal(e)
	}
	t.Fatal("crash point not reached", step, count)
}
func TestStoreAbruptCommitCrashMatrix(t *testing.T) {
	capture := false
	var trace []Event
	baseline := freshStore(t, WithFaultHook(func(event Event) error {
		if capture {
			trace = append(trace, event)
		}
		return nil
	}))
	commitFixture(t, baseline, pointerFixture(t, 1))
	receipt := prepareFixture(t, baseline, pointerFixture(t, 2))
	capture = true
	if e := baseline.WithLock(ctx, func(tx *Locked) error {
		if e := tx.RecordVerified(receipt); e != nil {
			return e
		}
		return tx.Commit(receipt)
	}); e != nil {
		t.Fatal(e)
	}
	expected, e := baseline.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for n, event := range trace {
		t.Run(fmt.Sprintf("%02d-%s-%s", n, event.Operation, event.Path), func(t *testing.T) {
			s := freshStore(t)
			commitFixture(t, s, pointerFixture(t, 1))
			r := prepareFixture(t, s, pointerFixture(t, 2))
			deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			command := exec.CommandContext(deadline, os.Args[0], "-test.run=^TestStoreCommitCrashHelper$", "-test.count=1")
			command.Env = append(os.Environ(), "TSURI_TEST_CRASH_STEP="+strconv.Itoa(n), "TSURI_TEST_CRASH_DIR="+s.Dir(), "TSURI_TEST_CRASH_OUTPUT="+filepath.Join(t.TempDir(), "public"))
			output, e := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 47 {
				t.Fatalf("crash subprocess: %v: %s", e, output)
			}
			if e = s.WithLock(ctx, func(tx *Locked) error {
				root, e := tx.Root()
				if e != nil {
					return e
				}
				if root.Pointer.Revision == 2 {
					j, e := tx.Journal()
					if e != nil {
						return e
					}
					if j != nil {
						t.Fatal("promotion not settled")
					}
					return nil
				}
				if root.Pointer.Revision != 1 {
					t.Fatal("mixed root after abrupt exit")
				}
				if e = tx.RecordVerified(r); e != nil {
					return e
				}
				return tx.Commit(r)
			}); e != nil {
				t.Fatal("crash left unrecoverable store or retained flock", e)
			}
			root, e := s.Root(ctx)
			if e != nil || root.Digest != expected.Digest {
				t.Fatal("crash recovery differs from complete candidate", e)
			}
		})
	}
}
func TestStoreInitialDirectoryFaults(t *testing.T) {
	var trace []Event
	s := freshStore(t, WithFaultHook(func(e Event) error { trace = append(trace, e); return nil }))
	p := pointerFixture(t, 1)
	if e := s.WithLock(ctx, func(tx *Locked) error { return tx.WriteCandidate(p) }); e != nil {
		t.Fatal(e)
	}
	for n, event := range trace {
		t.Run(fmt.Sprintf("%02d-%s", n, event.Operation), func(t *testing.T) {
			count := 0
			active := true
			fired := false
			fault := errors.New("initial store fault")
			s := freshStore(t, WithFaultHook(func(Event) error {
				if active {
					if count == n {
						fired = true
						count++
						return fault
					}
					count++
				}
				return nil
			}))
			if e := s.WithLock(ctx, func(tx *Locked) error { return tx.WriteCandidate(p) }); !fired || !errors.Is(e, fault) {
				t.Fatal("initial fault not propagated", e)
			}
			active = false
			if root, e := s.Root(ctx); e != nil || root != nil {
				t.Fatal("initial prepare fabricated root", e)
			}
			if e := s.WithLock(ctx, func(tx *Locked) error { return tx.WriteCandidate(p) }); e != nil {
				t.Fatal("initial store retry", e)
			}
			candidate, e := s.Candidate(ctx)
			if e != nil || candidate.Pointer.Revision != 1 {
				t.Fatal("candidate not recovered", e)
			}
		})
	}
}
