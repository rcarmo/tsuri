package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func TestStoreDurableFaultMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	injected := errors.New("durable-step fault")
	var events []Event
	capture := false
	baseline := freshStore(t, WithFaultHook(func(e Event) error {
		if capture {
			events = append(events, e)
		}
		return nil
	}))
	commitFixture(t, baseline, pointerFixture(t, 1))
	r := prepareFixture(t, baseline, pointerFixture(t, 2))
	capture = true
	if e := baseline.WithLock(ctx, func(tx *Locked) error {
		if e := tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	}); e != nil {
		t.Fatal(e)
	}
	expected, e := baseline.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if len(events) < 12 {
		t.Fatal("missing durable-step hooks", events)
	}
	for n, event := range events {
		t.Run(fmt.Sprintf("%02d-%s-%s", n, event.Operation, event.Path), func(t *testing.T) {
			active := false
			step := 0
			fired := false
			s := freshStore(t, WithFaultHook(func(Event) error {
				if active {
					if step == n {
						fired = true
						step++
						return injected
					}
					step++
				}
				return nil
			}))
			commitFixture(t, s, pointerFixture(t, 1))
			receipt := prepareFixture(t, s, pointerFixture(t, 2))
			active = true
			e := s.WithLock(ctx, func(tx *Locked) error {
				if e := tx.RecordVerified(receipt); e != nil {
					return e
				}
				return tx.Commit(receipt)
			})
			if !fired || !errors.Is(e, injected) {
				t.Fatalf("fault was not propagated: %v", e)
			}
			reopened, e := Open(s.Dir(), filepath.Join(t.TempDir(), "public"))
			if e != nil {
				t.Fatal(e)
			}
			if e = reopened.WithLock(ctx, func(tx *Locked) error {
				root, e := tx.Root()
				if e != nil {
					return e
				}
				if root == nil {
					t.Fatal("parent vanished")
				}
				switch root.Pointer.Revision {
				case 1:
					if e = tx.RecordVerified(receipt); e != nil {
						return e
					}
					return tx.Commit(receipt)
				case 2:
					j, e := tx.Journal()
					if e != nil {
						return e
					}
					if j != nil {
						t.Fatal("Settle left a verified promotion journal")
					}
					return nil
				default:
					t.Fatal("mixed generation", root.Pointer.Revision)
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
			final, e := reopened.Root(ctx)
			if e != nil || final.Digest != expected.Digest {
				t.Fatal("recovered pointer differs from complete candidate", final, e)
			}
		})
	}
}
func TestStoreCandidateAndObjectFaults(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	stored, d, e := format.Encode(format.KeyLeaf{Rows: []format.KeyRow{{SourceKey: "key", DocID: 0}}})
	if e != nil {
		t.Fatal(e)
	}
	for _, operation := range []string{"candidate", "object"} {
		t.Run(operation, func(t *testing.T) {
			var trace []Event
			capture := false
			s := freshStore(t, WithFaultHook(func(e Event) error {
				if capture {
					trace = append(trace, e)
				}
				return nil
			}))
			commitFixture(t, s, pointerFixture(t, 1))
			parent, _ := s.Root(ctx)
			capture = true
			work := func(tx *Locked) error {
				if operation == "candidate" {
					return tx.WriteCandidate(pointerFixture(t, 2))
				}
				return tx.PutObject(stored, d)
			}
			if e = s.WithLock(ctx, work); e != nil {
				t.Fatal(e)
			}
			for n, point := range trace {
				t.Run(fmt.Sprintf("%02d-%s", n, point.Operation), func(t *testing.T) {
					active := false
					count := 0
					fired := false
					fault := errors.New("write fault")
					subject := freshStore(t, WithFaultHook(func(Event) error {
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
					commitFixture(t, subject, pointerFixture(t, 1))
					active = true
					if e = subject.WithLock(ctx, work); !fired || !errors.Is(e, fault) {
						t.Fatal("missing injected fault", e)
					}
					active = false
					if root, e := subject.Root(ctx); e != nil || root.Digest != parent.Digest {
						t.Fatal("failed write changed parent", e)
					}
					if e = subject.WithLock(ctx, work); e != nil {
						t.Fatal("write retry", e)
					}
					if operation == "object" {
						if _, e = subject.Fetch(ctx, d); e != nil {
							t.Fatal(e)
						}
					}
				})
			}
		})
	}
}
func TestStoreContentBindingAndPanicUnlock(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s := freshStore(t)
	commitFixture(t, s, pointerFixture(t, 1))
	prepareFixture(t, s, pointerFixture(t, 2))
	p := pointerFixture(t, 2)
	p.Config.Metadata = []string{"forged"}
	b, e := EncodePointer(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "candidate.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(*Locked) error { t.Fatal("forged candidate passed Settle"); return nil }); CodeOf(e) != CodeCorruptState {
		t.Fatal(e)
	}
	clean := freshStore(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected callback panic")
			}
		}()
		_ = clean.WithLock(ctx, func(*Locked) error { panic("test") })
	}()
	timeout, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if e = clean.WithLock(timeout, func(*Locked) error { return nil }); e != nil {
		t.Fatal("panic retained lock", e)
	}
}
func TestStoreFlockProcessHelper(t *testing.T) {
	dir := os.Getenv("TSURI_TEST_LOCK_DIR")
	if dir == "" {
		return
	}
	s, e := Open(dir, os.Getenv("TSURI_TEST_LOCK_OUTPUT"))
	if e != nil {
		t.Fatal(e)
	}
	timeout, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if e = s.WithLock(timeout, func(*Locked) error { return nil }); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("directory flock was bypassed: %v", e)
	}
}
func TestStoreFlockAcrossProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	s := freshStore(t)
	if e := s.WithLock(ctx, func(*Locked) error {
		timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		command := exec.CommandContext(timeout, os.Args[0], "-test.run=^TestStoreFlockProcessHelper$", "-test.count=1")
		command.Env = append(os.Environ(), "TSURI_TEST_LOCK_DIR="+s.Dir(), "TSURI_TEST_LOCK_OUTPUT="+filepath.Join(t.TempDir(), "public"))
		output, e := command.CombinedOutput()
		if e != nil {
			return fmt.Errorf("flock subprocess: %w: %s", e, output)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
