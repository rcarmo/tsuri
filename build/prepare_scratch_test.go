package build

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/state"
)

func TestPrepareInitialScratchSafety(t *testing.T) {
	t.Run("new dry run scratch", func(t *testing.T) {
		s := prepareStore(t)
		options := prepareOptions()
		options.DryRun = true
		options.ScratchDir = filepath.Join(t.TempDir(), "not-yet-created")
		plan, err := Prepare(context.Background(), s, upserts(document(t, "a")), options)
		if err != nil || plan == nil || !plan.DryRun {
			t.Fatalf("initial dry run: %v", err)
		}
		scratch, err := state.Open(options.ScratchDir, s.OutputDir())
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := scratch.Candidate(context.Background())
		if err != nil || candidate == nil {
			t.Fatal("scratch candidate missing", err)
		}
		root, err := s.Root(context.Background())
		if err != nil || root != nil {
			t.Fatal("dry run changed source root", err)
		}
	})
	for _, target := range []string{"private", "output", "private-symlink"} {
		t.Run(target, func(t *testing.T) {
			s := prepareStore(t)
			options := prepareOptions()
			doc := document(t, "a")
			prepareRequired(t, s, upserts(doc), options)
			before := fileSnapshot(t, s.Dir())
			switch target {
			case "private":
				options.ScratchDir = s.Dir()
			case "output":
				if err := os.MkdirAll(s.OutputDir(), 0700); err != nil {
					t.Fatal(err)
				}
				options.ScratchDir = s.OutputDir()
			default:
				options.ScratchDir = filepath.Join(t.TempDir(), "store-link")
				if err := os.Symlink(s.Dir(), options.ScratchDir); err != nil {
					t.Fatal(err)
				}
			}
			doc.Title = "different"
			plan, err := Prepare(context.Background(), s, upserts(doc), options)
			if plan != nil || state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatalf("overlap accepted: %v %v", plan != nil, err)
			}
			if !equalSnapshots(before, fileSnapshot(t, s.Dir())) {
				t.Fatal("unsafe scratch changed private state")
			}
		})
	}
}
