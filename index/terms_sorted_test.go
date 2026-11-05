package index

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestSortedTermsCanonical(t *testing.T) {
	docs := largeTerms(1500)
	for i := range docs {
		docs[i].Analysis.WordCount = 8
		docs[i].Analysis.Terms = append(docs[i].Analysis.Terms,
			analysis.Term{Key: "w:rare", Surface: "café", Position: 1, Weight: 72, Origin: "heading", Kind: analysis.KindWord})
	}
	want, err := BuildTerms(context.Background(), "en", "body", docs)
	if err != nil {
		t.Fatal(err)
	}
	rows := occurrences(docs)
	rng := rand.New(rand.NewPCG(73, 1))
	rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
	before := append([]TermOccurrence(nil), rows...)
	scratch := t.TempDir()
	marker := filepath.Join(scratch, "keep")
	if err := os.WriteFile(marker, []byte("owned by caller"), 0o600); err != nil {
		t.Fatal(err)
	}
	objects := map[format.Digest]tree.Object{}
	root, err := BuildTermsSorted(context.Background(), "en", "body", scratch, 8, occurrenceSource(rows), func(o tree.Object) error {
		objects[o.Descriptor.Digest] = o
		return nil
	})
	if err != nil || !reflect.DeepEqual(root, want.Root) {
		t.Fatalf("root: %v", err)
	}
	wantObjects := map[format.Digest]tree.Object{}
	for _, o := range want.Objects {
		wantObjects[o.Descriptor.Digest] = o
	}
	if !reflect.DeepEqual(objects, wantObjects) || !reflect.DeepEqual(rows, before) {
		t.Fatal("objects or input differ")
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep" {
		t.Fatalf("scratch cleanup: %v %v", entries, err)
	}
}

// The 8,000 ordered rows span exactly two initial runs. During the first
// posting emission, direct merge keeps only those runs in scratch.
func TestSortedTermsDirectFinalMerge(t *testing.T) {
	scratch := t.TempDir()
	rows := occurrences(largeTerms(8000))
	if len(rows) < 2 {
		t.Fatal("fixture needs multiple occurrences")
	}
	batch := (len(rows) + 1) / 2
	observed := false
	_, err := BuildTermsSorted(context.Background(), "en", "body", scratch, batch, occurrenceSource(rows), func(tree.Object) error {
		if observed {
			return nil
		}
		observed = true
		dirs, err := os.ReadDir(scratch)
		if err != nil || len(dirs) != 1 || !dirs[0].IsDir() {
			return errors.New("sort scratch directory missing")
		}
		files, err := os.ReadDir(filepath.Join(scratch, dirs[0].Name()))
		if err != nil {
			return err
		}
		if len(files) != 2 {
			return fmt.Errorf("final merge retains %d runs; want 2", len(files))
		}
		return nil
	})
	if err != nil || !observed {
		t.Fatalf("direct merge: observed=%v err=%v", observed, err)
	}
}

func TestSortedTermsRemoveExhaustedFinalRuns(t *testing.T) {
	scratch := t.TempDir()
	rows := occurrences(largeTerms(1000))
	if len(rows) < 2 {
		t.Fatal("fixture needs multiple occurrences")
	}
	batch := (len(rows) + 1) / 2
	lastID := rows[len(rows)-1].ID
	observedRuns := -1
	ctx := ObservePostings(context.Background(), func(_ string, _ string, id uint32) {
		if id != lastID || observedRuns >= 0 {
			return
		}
		dirs, err := os.ReadDir(scratch)
		if err != nil || len(dirs) != 1 {
			t.Fatalf("sort scratch: %v %v", dirs, err)
		}
		files, err := os.ReadDir(filepath.Join(scratch, dirs[0].Name()))
		if err != nil {
			t.Fatal(err)
		}
		observedRuns = 0
		for _, file := range files {
			if strings.HasPrefix(file.Name(), "run-") {
				observedRuns++
			}
		}
	})
	_, err := BuildTermsSorted(ctx, "en", "body", scratch, batch, occurrenceSource(rows), func(tree.Object) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if observedRuns != 0 {
		t.Fatalf("final posting observed %d live runs; want 0", observedRuns)
	}
}

func TestSortedTermsRetirementFailure(t *testing.T) {
	scratch := t.TempDir()
	rows := occurrences(largeTerms(1000))
	removed := false
	var removeErr error
	ctx := ObservePostings(context.Background(), func(_ string, _ string, id uint32) {
		if id != rows[0].ID || removed {
			return
		}
		dirs, err := os.ReadDir(scratch)
		if err != nil || len(dirs) != 1 {
			removeErr = fmt.Errorf("sort scratch: %v %v", dirs, err)
			return
		}
		dir := filepath.Join(scratch, dirs[0].Name())
		files, err := os.ReadDir(dir)
		if err != nil || len(files) == 0 {
			removeErr = fmt.Errorf("sort runs: %v %v", files, err)
			return
		}
		removed = true
		removeErr = os.Remove(filepath.Join(dir, files[0].Name()))
	})
	root, err := BuildTermsSorted(ctx, "en", "body", scratch, (len(rows)+1)/2, occurrenceSource(rows), func(tree.Object) error { return nil })
	if removeErr != nil || !removed || err == nil || !reflect.DeepEqual(root, format.Root{}) {
		t.Fatalf("removed run accepted: removed=%v remove=%v root=%+v error=%v", removed, removeErr, root, err)
	}
	entries, readErr := os.ReadDir(scratch)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("scratch cleanup: %v %v", entries, readErr)
	}
}

func TestSortedTermsFailures(t *testing.T) {
	rows := occurrences(largeTerms(40))
	failure := errors.New("test failure")
	for _, at := range []string{"source", "sink", "cancel"} {
		t.Run(at, func(t *testing.T) {
			scratch := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			next := occurrenceSource(rows)
			count := 0
			root, err := BuildTermsSorted(ctx, "en", "body", scratch, 2, func() (TermOccurrence, bool, error) {
				count++
				if at == "source" && count == 10 {
					return TermOccurrence{}, false, failure
				}
				if at == "cancel" && count == 10 {
					cancel()
				}
				return next()
			}, func(tree.Object) error {
				if at == "sink" {
					return failure
				}
				return nil
			})
			want := failure
			if at == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) || !reflect.DeepEqual(root, format.Root{}) {
				t.Fatalf("root %+v error %v", root, err)
			}
			entries, readErr := os.ReadDir(scratch)
			if readErr != nil || len(entries) != 0 {
				t.Fatalf("scratch cleanup: %v %v", entries, readErr)
			}
		})
	}
}
