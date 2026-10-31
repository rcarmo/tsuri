package publish

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// Replace the head during the candidate's manifest read, after verify's first
// head check. Dependencies of both generations remain available.
type verificationHeadHost struct {
	*LocalHost
	candidate, foreign []byte
	manifest           string
	armed              bool
}

func (h *verificationHeadHost) Get(ctx context.Context, path string, limit int64) ([]byte, error) {
	b, err := h.LocalHost.Get(ctx, path, limit)
	if err == nil && h.armed && path == h.manifest {
		h.armed = false
		if err := h.LocalHost.SwapHead(ctx, Tag(h.candidate), h.foreign); err != nil {
			return nil, err
		}
	}
	return b, err
}
func (h *verificationHeadHost) SwapHead(ctx context.Context, tag string, body []byte) error {
	err := h.LocalHost.SwapHead(ctx, tag, body)
	if err == nil {
		h.armed = true
	}
	return err
}

func TestVerificationPinsCandidateAndRechecksHead(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		for _, phase := range []string{"stable", "closure", "smoke"} {
			name := phase
			if recovery {
				name += "/recovery"
			}
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				store, local, _ := newHost(t)
				p, sink := plan(t, state.New("candidate", build.Defaults(state.Options{})), "a", "heron")
				foreign, files := plan(t, state.New("foreign", build.Defaults(state.Options{})), "b", "gull")
				for path, b := range files {
					if err := local.Put(ctx, path, b, "", ""); err != nil {
						t.Fatal(err)
					}
				}
				h := &verificationHeadHost{LocalHost: local, candidate: p.Head, foreign: foreign.Head}
				if phase == "closure" {
					h.manifest = p.Manifest.Path
				}
				smokeCalls := 0
				opt := Options{Smoke: func(ctx context.Context, e *search.Engine) error {
					smokeCalls++
					if e.Manifest().Lineage != p.Lineage {
						t.Errorf("smoke opened foreign generation %q", e.Manifest().Lineage)
					}
					if phase == "smoke" {
						return local.SwapHead(ctx, Tag(p.Head), foreign.Head)
					}
					return nil
				}}
				var receipt state.Receipt
				var err error
				if recovery {
					// Leave an ordinary visible, unverified candidate for recovery.
					_, _, err = Publish(ctx, store, local, p, sink, Options{Smoke: func(context.Context, *search.Engine) error { return errors.New("pause for recovery") }})
					if CodeOf(err) != CodeVerify {
						t.Fatal(err)
					}
					h.armed = true
					receipt, _, err = Recover(ctx, store, h, opt)
				} else {
					receipt, _, err = Publish(ctx, store, h, p, sink, opt)
				}
				if phase == "stable" {
					if err != nil || !receipt.Verified || smokeCalls != 1 {
						t.Fatalf("stable verification: %+v calls=%d err=%v", receipt, smokeCalls, err)
					}
					if err := store.Commit(receipt); err != nil {
						t.Fatal(err)
					}
					return
				}
				if CodeOf(err) != CodeConflict || receipt.Verified {
					t.Fatalf("foreign head accepted: verified=%v err=%v", receipt.Verified, err)
				}
				journal, err := store.Journal()
				if err != nil || journal == nil || !journal.Blocking() || journal.Phase == state.PhaseVerified {
					t.Fatalf("conflict lost blocking state: %+v err=%v", journal, err)
				}
			})
		}
	}
}
