package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

type interruptedInput struct{}

func (interruptedInput) Read([]byte) (int, error) { return 0, errors.New("input failed") }

func TestPlanInputSnapshot(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	data := bytes.Repeat([]byte("private extraction snapshot\x00"), 5000)
	want := format.Digest(fmt.Sprintf("%x", sha256.Sum256(data)))
	var digest format.Digest
	var size int64
	if err := s.WithLock(ctx, func(tx *Locked) error {
		var err error
		digest, size, err = tx.PutPlanInput(bytes.NewReader(data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if digest != want || size != int64(len(data)) {
		t.Fatalf("identity %s %d", digest, size)
	}
	f, err := s.OpenPlanInput(ctx, digest, size)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("snapshot differs")
	}
	if err := s.WithLock(ctx, func(tx *Locked) error {
		d, n, err := tx.PutPlanInput(bytes.NewReader(data))
		if err == nil && (d != digest || n != size) {
			t.Fatal("reuse identity differs")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanInputSnapshotFailures(t *testing.T) {
	ctx := context.Background()
	s := freshStore(t)
	var digest format.Digest
	var size int64
	if err := s.WithLock(ctx, func(tx *Locked) error {
		if err := tx.WritePlan([]byte("existing handoff")); err != nil {
			return err
		}
		var err error
		digest, size, err = tx.PutPlanInput(bytes.NewBufferString("original"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.WithLock(ctx, func(tx *Locked) error { _, _, err := tx.PutPlanInput(interruptedInput{}); return err }); err == nil {
		t.Fatal("accepted failed input")
	}
	plan, err := s.ReadPlan(ctx)
	if err != nil || string(plan) != "existing handoff" {
		t.Fatalf("handoff changed: %q %v", plan, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.OpenPlanInput(cancelled, digest, size); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled open: %v", err)
	}
	if _, err := s.OpenPlanInput(ctx, digest, size+1); err == nil {
		t.Fatal("accepted wrong size")
	}
	path := filepath.Join(s.Dir(), "plan-inputs", string(digest))
	if err := os.WriteFile(path, []byte("forgery!"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenPlanInput(ctx, digest, size); err == nil {
		t.Fatal("accepted corrupt input")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(s.Dir(), "plan.json"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenPlanInput(ctx, digest, size); err == nil {
		t.Fatal("accepted symbolic link")
	}
}
