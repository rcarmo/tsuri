// Package publish executes a prepared plan against a static host with
// head-last conditional publication, a private journal and receipts.
package publish

import (
	"context"

	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// Failure codes.
const (
	CodeBlocked     format.Code = "blocked"
	CodeConflict    format.Code = "conflict"
	CodeUpload      format.Code = "upload"
	CodeInvalidPlan format.Code = "invalid_plan"
	CodeVerify      format.Code = "verification"
	CodeNoRecovery  format.Code = "nothing_to_recover"
)

// Error is a publication failure.
type Error struct {
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri publish: %s: %v", e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a publish, state or search error.
func CodeOf(err error) format.Code {
	panic("not implemented")
}

func fail(code format.Code, err error) error { return &Error{Code: code, Err: err} }

// ErrPrecondition is returned by Host.SwapHead when the current head does
// not carry the expected tag.
var ErrPrecondition = errors.New("head precondition failed")

// Host is a static host. Any SwapHead error other than ErrPrecondition is
// treated as uncertain.
type Host interface {
	Put(ctx context.Context, path string, body []byte, contentType, cacheControl string) error
	Get(ctx context.Context, path string, limit int64) ([]byte, error)
	// ReadHead returns the head and its tag; a missing head has tag "".
	ReadHead(ctx context.Context) (body []byte, tag string, err error)
	// SwapHead replaces the head only when its tag is ifTag.
	SwapHead(ctx context.Context, ifTag string, body []byte) error
}

// Tag returns the tag of head bytes, "" for none.
func Tag(head []byte) string {
	panic("not implemented")
}

// fetcher adapts a Host to search.Fetcher.
type fetcher struct{ host Host }

func (f fetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	return *new([]byte), notImplemented{}
}

// Fetcher returns a search.Fetcher reading from host.
func Fetcher(host Host) search.Fetcher {
	panic("not implemented")
}

// LocalHost publishes into a directory. Its head swap is guarded by a
// process-wide lock and is safe for one publishing process.
type LocalHost struct {
	Dir string
	mu  sync.Mutex
}

func (h *LocalHost) full(p string) (string, error) {
	if !fs.ValidPath(p) || p == "." {
		return "", fmt.Errorf("invalid path %q", p)
	}
	return filepath.Join(h.Dir, filepath.FromSlash(p)), nil
}

func writeAtomic(full string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(full), ".tsuri-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}

// Put implements Host. An identical existing file is left untouched.
func (h *LocalHost) Put(_ context.Context, p string, body []byte, _, _ string) error {
	return notImplemented{}
}

// Get implements Host.
func (h *LocalHost) Get(_ context.Context, p string, limit int64) ([]byte, error) {
	return *new([]byte), notImplemented{}
}

// ReadHead implements Host.
func (h *LocalHost) ReadHead(ctx context.Context) ([]byte, string, error) {
	return *new([]byte), *new(string), notImplemented{}
}

// SwapHead implements Host.
func (h *LocalHost) SwapHead(ctx context.Context, ifTag string, body []byte) error {
	return notImplemented{}
}

func validPublicPath(p string) bool {
	if p != path.Clean(p) || !fs.ValidPath(p) {
		return false
	}
	for _, prefix := range []string{"objects/", "fragments/", "manifests/"} {
		if strings.HasPrefix(p, prefix) && !strings.Contains(p[len(prefix):], "/") {
			return true
		}
	}
	return false
}

// CheckPlan validates a plan against its staged bytes and the trusted
// parent inventory.
func CheckPlan(plan *build.Plan, src build.ObjectSource, parent map[string]uint32) error {
	return notImplemented{}
}

// Every object reachable from the manifest is uploaded or reused.

// the parent's closure is complete

// Options control Publish and Recover.
type Options struct {
	DryRun bool
	// Smoke runs after the head switch against the published head.
	Smoke func(ctx context.Context, e *search.Engine) error
}

// Report lists the phases a publication went through.
type Report struct {
	Phases   []string `json:"phases"`
	Uploaded []string `json:"uploaded"`
	Retries  int      `json:"head_retries"`
}

// Publish publishes plan to host. On success the journal is verified and
// the caller commits the receipt with store.Commit.
func Publish(ctx context.Context, store state.DirStore, host Host, plan *build.Plan, src build.ObjectSource, opt Options) (state.Receipt, *Report, error) {
	return *new(state.Receipt), *new(*Report), notImplemented{}
}

// The head must still be the parent before anything is uploaded.

func conflict(store state.DirStore, j *state.Journal, err error) error {
	j.Phase = state.PhaseConflict
	j.Note = err.Error()
	if serr := store.SaveJournal(j); serr != nil {
		return serr
	}
	return fail(CodeConflict, err)
}

// swap switches the head conditionally and reconciles uncertain results.
func swap(ctx context.Context, store state.DirStore, host Host, j *state.Journal, head []byte, rep *Report) error {
	for attempt := 0; ; attempt++ {
		err := host.SwapHead(ctx, j.ParentTag, head)
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrPrecondition) {
			return conflict(store, j, err)
		}
		// Uncertain: read the head back.
		_, tag, rerr := host.ReadHead(ctx)
		switch {
		case rerr != nil:
			return fail(CodeUpload, fmt.Errorf("uncertain head write (%v) and read-back failed: %w", err, rerr))
		case tag == j.CandTag:
			return nil
		case tag == j.ParentTag && attempt < 3:
			rep.Retries++
			continue
		case tag == j.ParentTag:
			return fail(CodeUpload, fmt.Errorf("head write still uncertain after %d attempts: %w", attempt+1, err))
		default:
			return conflict(store, j, fmt.Errorf("head %s is neither parent nor candidate after an uncertain write", tag))
		}
	}
}

// verify checks the visible head and its closure and runs the smoke check.
func verify(ctx context.Context, store state.DirStore, host Host, j *state.Journal, opt Options, rep *Report) (state.Receipt, *Report, error) {
	var none state.Receipt
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return none, rep, fail(CodeVerify, err)
	}
	if tag != j.CandTag {
		return none, rep, conflict(store, j, fmt.Errorf("head %s is not the candidate %s", tag, j.CandTag))
	}
	if _, err := search.Verify(ctx, Fetcher(host)); err != nil {
		return none, rep, fail(CodeVerify, err)
	}
	if opt.Smoke != nil {
		e, err := search.Open(ctx, Fetcher(host))
		if err != nil {
			return none, rep, fail(CodeVerify, err)
		}
		if err := opt.Smoke(ctx, e); err != nil {
			return none, rep, fail(CodeVerify, fmt.Errorf("smoke: %w", err))
		}
	}
	j.Phase = state.PhaseVerified
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhaseVerified)
	return state.Receipt{Lineage: j.Lineage, Revision: j.Revision, Parent: j.Parent, Candidate: j.Candidate, Verified: true}, rep, nil
}

// Recover finishes a publication whose head is visible but unverified.
// When the head still shows the parent, the journal is cleared so the
// stored candidate can be prepared and published again.
func Recover(ctx context.Context, store state.DirStore, host Host, opt Options) (state.Receipt, *Report, error) {
	return *new(state.Receipt), *new(*Report), notImplemented{}
}

// Rollback conditionally restores the parent head while the head is still
// the journal's candidate, then clears the journal. It does not restore
// site pages.
func Rollback(ctx context.Context, store state.DirStore, host Host) error {
	return notImplemented{}
}

type notImplemented struct{}

func (notImplemented) Error() string { return "not implemented" }
