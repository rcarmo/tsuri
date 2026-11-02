package publish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

func hostHead(t testing.TB, label string) []byte {
	t.Helper()
	digest := hash([]byte(label))
	raw, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: "manifests/" + string(digest) + ".cbor.gz", Digest: digest, Size: 100}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func openHost(t testing.TB, dir string, options LocalHostOptions) *LocalHost {
	t.Helper()
	h, err := NewLocalHost(context.Background(), dir, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	return h
}
func TestLocalHostImmutableBoundaries(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "public")
	h := openHost(t, dir, LocalHostOptions{})
	raw := []byte("immutable bytes")
	name := "objects/" + string(hash(raw)) + ".cbor.gz"
	if err := h.Put(ctx, name, raw); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Put(ctx, name, bytes.Clone(raw)); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filepath.Join(dir, name))
	if err != nil || !after.ModTime().Equal(info.ModTime()) {
		t.Fatal("retry rewrote immutable file", err)
	}
	got, err := h.Read(ctx, name, uint32(len(raw)))
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("read differs", err)
	}
	if _, err = h.Read(ctx, name, uint32(len(raw)-1)); err == nil {
		t.Fatal("oversize read accepted")
	}
	if err = h.Put(ctx, name, []byte("different")); err == nil {
		t.Fatal("immutable replacement accepted")
	}
	for _, bad := range []string{"head.json", "root.json", "../private", "/absolute", "objects/not-a-digest.cbor.gz", "client/../escape", "objects\\escape"} {
		if err = h.Put(ctx, bad, raw); err == nil {
			t.Fatal("unsafe put", bad)
		}
		if err = h.Delete(ctx, bad); err == nil {
			t.Fatal("unsafe delete", bad)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err = os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(dir, "client", "escape")); errors.Is(err, os.ErrNotExist) {
		if err = os.Mkdir(filepath.Join(dir, "client"), 0755); err != nil {
			t.Fatal(err)
		}
		err = os.Symlink(outside, filepath.Join(dir, "client", "escape"))
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Read(ctx, "client/escape", 100); err == nil {
		t.Fatal("escaped read")
	}
	if err = h.Put(ctx, "client/escape", raw); err == nil {
		t.Fatal("symlink write")
	}
	if err = h.Delete(ctx, name); err != nil {
		t.Fatal(err)
	}
	if err = h.Delete(ctx, name); err != nil {
		t.Fatal("missing deletion failed", err)
	}
	if _, err = h.Read(ctx, name, 100); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("missing read did not preserve fs.ErrNotExist", err)
	}
}
func TestLocalHostConditionalConcurrency(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	h := openHost(t, dir, LocalHostOptions{})
	state, err := h.Head(ctx)
	if err != nil || state.Bytes != nil || state.ETag != "" {
		t.Fatal("initial head is not absent", state, err)
	}
	first := hostHead(t, "first")
	if err = h.SwapHead(ctx, "", first); err != nil {
		t.Fatal(err)
	}
	state, err = h.Head(ctx)
	if err != nil || !bytes.Equal(state.Bytes, first) || state.ETag == "" {
		t.Fatal(err)
	}
	hosts := make([]*LocalHost, 8)
	for i := range hosts {
		hosts[i] = openHost(t, dir, LocalHostOptions{})
	}
	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i, h := range hosts {
		next := hostHead(t, fmt.Sprint(i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := h.SwapHead(ctx, state.ETag, next)
			if err == nil {
				wins.Add(1)
			} else if errors.Is(err, ErrPrecondition) {
				conflicts.Add(1)
			} else {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != 7 {
		t.Fatal("CAS not linearizable", wins.Load(), conflicts.Load())
	}
	current, err := h.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.SwapHead(ctx, current.ETag, nil); err != nil {
		t.Fatal(err)
	}
	absent, err := h.Head(ctx)
	if err != nil || absent.Bytes != nil {
		t.Fatal("conditional initial rollback failed", err)
	}
	if err = h.SwapHead(ctx, current.ETag, first); !errors.Is(err, ErrPrecondition) {
		t.Fatal("stale delete ETag accepted", err)
	}
}
func TestLocalHostCancellationAndUncertainty(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fault := errors.New("durability failure")
	enabled := false
	h := openHost(t, dir, LocalHostOptions{Fault: func(point string) error {
		if enabled && point == "head-renamed" {
			return fault
		}
		return nil
	}})
	a, b := hostHead(t, "a"), hostHead(t, "b")
	if err := h.SwapHead(ctx, "", a); err != nil {
		t.Fatal(err)
	}
	old, err := h.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	enabled = true
	err = h.SwapHead(ctx, old.ETag, b)
	if !errors.Is(err, ErrUncertain) || !errors.Is(err, fault) {
		t.Fatal("applied switch was not uncertain", err)
	}
	state, err := h.Head(ctx)
	if err != nil || !bytes.Equal(state.Bytes, b) {
		t.Fatal("readback did not resolve applied bytes", err)
	}
	if err = h.SwapHead(ctx, old.ETag, a); !errors.Is(err, ErrPrecondition) {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	blocking := openHost(t, dir, LocalHostOptions{Fault: func(point string) error {
		if point == "head-created" {
			close(entered)
			<-release
		}
		return nil
	}})
	result := make(chan error, 1)
	go func() { result <- blocking.SwapHead(ctx, state.ETag, a) }()
	<-entered
	cancelled, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	other := openHost(t, dir, LocalHostOptions{})
	err = other.SwapHead(cancelled, state.ETag, a)
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lock wait ignored cancellation", err)
	}
	if err = <-result; err != nil {
		t.Fatal(err)
	}
}
func TestLocalHostProcess(t *testing.T) {
	if os.Getenv("TSURI_HOST_CHILD") == "1" {
		h, err := NewLocalHost(context.Background(), os.Getenv("TSURI_HOST_DIR"), LocalHostOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		err = h.SwapHead(context.Background(), os.Getenv("TSURI_HOST_ETAG"), hostHead(t, os.Getenv("TSURI_HOST_LABEL")))
		if err == nil {
			fmt.Println("HOST-WINNER")
		} else if errors.Is(err, ErrPrecondition) {
			fmt.Println("HOST-CONFLICT")
		} else {
			t.Fatal(err)
		}
		return
	}
	ctx := context.Background()
	dir := t.TempDir()
	h := openHost(t, dir, LocalHostOptions{})
	if err := h.SwapHead(ctx, "", hostHead(t, "initial")); err != nil {
		t.Fatal(err)
	}
	old, err := h.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]bytes.Buffer, 2)
	commands := make([]*exec.Cmd, 2)
	for i := range commands {
		cmd := exec.Command(exe, "-test.run=^TestLocalHostProcess$")
		cmd.Env = append(os.Environ(), "TSURI_HOST_CHILD=1", "TSURI_HOST_DIR="+dir, "TSURI_HOST_ETAG="+old.ETag, "TSURI_HOST_LABEL="+fmt.Sprint(i))
		cmd.Stdout = &out[i]
		cmd.Stderr = &out[i]
		commands[i] = cmd
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}
	wins, conflicts := 0, 0
	for i, cmd := range commands {
		if err = cmd.Wait(); err != nil {
			t.Fatal(err, out[i].String())
		}
		if strings.Contains(out[i].String(), "HOST-WINNER") {
			wins++
		}
		if strings.Contains(out[i].String(), "HOST-CONFLICT") {
			conflicts++
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("process CAS not serialized", wins, conflicts)
	}
}
func TestLocalHostScenarios(t *testing.T) {
	verified := false
	done := func() error {
		if !verified {
			return errors.New("host assertion not executed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "host", Options: &godog.Options{Format: "progress", Paths: []string{"specs/host.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		for _, pattern := range []string{`^a confined local public directory$`, `^local hosts sharing one public directory$`, `^a local host with injected durability failures$`} {
			s.Step(pattern, func() error { verified = false; return nil })
		}
		s.Step(`^immutable files are written retried read and deleted$`, func() error { verified = t.Run("immutable", TestLocalHostImmutableBoundaries); return done() })
		s.Step(`^competing conditional head switches run$`, func() error {
			verified = t.Run("concurrent", TestLocalHostConditionalConcurrency) && t.Run("process", TestLocalHostProcess)
			return done()
		})
		s.Step(`^a head mutation has occurred before failure$`, func() error { verified = t.Run("uncertainty", TestLocalHostCancellationAndUncertainty); return done() })
		for _, pattern := range []string{`^bytes limits modification times and path boundaries are enforced$`, `^only one writer wins each precondition and cancellation is honoured$`, `^read-back resolves its bytes and the failed switch is uncertain$`} {
			s.Step(pattern, done)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("host scenarios failed")
	}
}

func TestLocalHostDurabilityMatrix(t *testing.T) {
	for _, point := range []string{"head-created", "head-written", "head-synced", "head-closed", "head-renamed", "head-directory-synced", "head-remove-pending", "head-removed"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			active := false
			fault := errors.New("stop at " + point)
			h := openHost(t, t.TempDir(), LocalHostOptions{Fault: func(name string) error {
				if active && name == point {
					return fault
				}
				return nil
			}})
			a, b := hostHead(t, "a"), hostHead(t, "b")
			if err := h.SwapHead(ctx, "", a); err != nil {
				t.Fatal(err)
			}
			state, err := h.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			active = true
			deleting := strings.HasPrefix(point, "head-remove")
			replacement := b
			if deleting {
				replacement = nil
			}
			err = h.SwapHead(ctx, state.ETag, replacement)
			if !errors.Is(err, fault) {
				t.Fatal("fault not preserved", err)
			}
			applied := point == "head-renamed" || point == "head-directory-synced" || point == "head-removed"
			if errors.Is(err, ErrUncertain) != applied {
				t.Fatal("wrong uncertain boundary", point, err)
			}
			current, err := h.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			want := a
			if applied {
				want = replacement
			}
			if !bytes.Equal(current.Bytes, want) {
				t.Fatal("wrong readback at durability boundary", point)
			}
			active = false
			if err = h.SwapHead(ctx, current.ETag, a); err != nil {
				t.Fatal("retry failed", err)
			}
		})
	}
}
func TestLocalHostProcessBlockedCancellation(t *testing.T) {
	if os.Getenv("TSURI_HOST_BLOCKED_CHILD") == "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		h, err := NewLocalHost(ctx, os.Getenv("TSURI_HOST_DIR"), LocalHostOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		err = h.SwapHead(ctx, os.Getenv("TSURI_HOST_ETAG"), hostHead(t, "child"))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("cross-process directory lock not held", err)
		}
		fmt.Println("HOST-CANCELLED")
		return
	}
	ctx := context.Background()
	dir := t.TempDir()
	enabled := false
	entered, release := make(chan struct{}), make(chan struct{})
	h := openHost(t, dir, LocalHostOptions{Fault: func(point string) error {
		if enabled && point == "head-created" {
			close(entered)
			<-release
		}
		return nil
	}})
	if err := h.SwapHead(ctx, "", hostHead(t, "initial")); err != nil {
		t.Fatal(err)
	}
	old, err := h.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	enabled = true
	result := make(chan error, 1)
	go func() { result <- h.SwapHead(ctx, old.ETag, hostHead(t, "parent")) }()
	<-entered
	exe, err := os.Executable()
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	command := exec.Command(exe, "-test.run=^TestLocalHostProcessBlockedCancellation$")
	command.Env = append(os.Environ(), "TSURI_HOST_BLOCKED_CHILD=1", "TSURI_HOST_DIR="+dir, "TSURI_HOST_ETAG="+old.ETag)
	output, childErr := command.CombinedOutput()
	close(release)
	parentErr := <-result
	if childErr != nil || !strings.Contains(string(output), "HOST-CANCELLED") {
		t.Fatal("process acquired lock held by parent", childErr, string(output))
	}
	if parentErr != nil {
		t.Fatal(parentErr)
	}
}
