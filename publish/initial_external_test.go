package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/index"
)

func TestInitialVerificationTermLifetime(t *testing.T) {
	s, p, _, _ := preparedEnvelope(t)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	private, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, change := range private.Changes {
		if change.Analysis == nil {
			continue
		}
		for _, field := range change.Analysis.Fields {
			found = true
			if len(field.Analysis.Terms) != 0 {
				t.Fatal("initial private proof retained analysed terms")
			}
		}
	}
	if !found {
		t.Fatal("initial proof lacked field counts")
	}
	if _, err := checkPublic(context.Background(), s.Fetch, p, e, private); err != nil {
		t.Fatal(err)
	}
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
}

func TestSpooledVerificationDocumentLifetime(t *testing.T) {
	s, p, _, _ := spooledPlanFixture(t)
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	before := objectFiles(t, s)
	e, err := checkEnvelope(context.Background(), s, p)
	if err != nil {
		t.Fatal(err)
	}
	private, err := checkPrivate(context.Background(), s.Fetch, p, e)
	if err != nil {
		t.Fatal(err)
	}
	if len(private.Changes) == 0 {
		t.Fatal("private proof has no changes")
	}
	for _, change := range private.Changes {
		if change.After == nil || len(change.After.FieldKeys) != 0 || change.Analysis == nil || len(change.Analysis.Contribution.FieldKeys) != 0 {
			t.Fatal("initial private proof retained document field keys")
		}
	}
	if err := CheckPlan(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("verification scratch not removed: %v %v", entries, err)
	}
	if !reflect.DeepEqual(before, objectFiles(t, s)) {
		t.Fatal("verification changed private files")
	}
}

func TestInitialVerificationExternalTerms(t *testing.T) {
	s, p, _, _ := preparedEnvelope(t)
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	before := objectFiles(t, s)
	observed := false
	ctx := index.ObservePostings(context.Background(), func(string, string, uint32) {
		entries, err := os.ReadDir(scratch)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), "terms-sort-") {
				observed = true
			}
		}
	})
	if err := CheckPlan(ctx, s, p); err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("initial verification did not externally sort occurrences")
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("verification scratch not removed: %v %v", entries, err)
	}
	if !reflect.DeepEqual(before, objectFiles(t, s)) {
		t.Fatal("verification changed private files")
	}

	t.Setenv("TMPDIR", filepath.Join(scratch, "missing"))
	if err := CheckPlan(context.Background(), s, p); err == nil {
		t.Fatal("unavailable external sort scratch accepted")
	}
	if !reflect.DeepEqual(before, objectFiles(t, s)) {
		t.Fatal("failed verification changed private files")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CheckPlan(ctx, s, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation returned %v", err)
	}
}
