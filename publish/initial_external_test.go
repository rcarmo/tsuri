package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestInitialVerificationTermLifetime(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
	if testing.Short() {
		t.Skip("full suite")
	}
	s, p, _, _ := spooledPlanFixtureWithCount(t, 1440)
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

func TestSpooledVerificationDocumentScratchFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"unavailable", "removed", "altered", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, p, _, _ := spooledPlanFixtureWithCount(t, 1440)
			scratch := t.TempDir()
			if mode == "unavailable" {
				t.Setenv("TMPDIR", filepath.Join(scratch, "missing"))
			} else {
				t.Setenv("TMPDIR", scratch)
			}
			before := objectFiles(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			observed := false
			var callbackErr error
			ctx = tree.Observe(ctx, tree.Observer{Chunk: func(role format.Role, _ format.Descriptor) {
				if role != format.RoleDocs || observed {
					return
				}
				observed = true
				entries, err := os.ReadDir(scratch)
				if err != nil {
					callbackErr = err
					return
				}
				for _, entry := range entries {
					if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "documents-spool-") {
						continue
					}
					path := filepath.Join(scratch, entry.Name(), "records-000000")
					switch mode {
					case "removed":
						callbackErr = os.Remove(path)
					case "altered":
						callbackErr = os.Truncate(path, 0)
					case "cancelled":
						cancel()
					}
					return
				}
				callbackErr = errors.New("document record scratch not found")
			}})
			host := &protocolHost{Host: openHost(t, s.OutputDir(), LocalHostOptions{})}
			receipt, err := Publish(ctx, s, host, p, Options{Verify: VerifyCandidate})
			if callbackErr != nil {
				t.Fatal(callbackErr)
			}
			if err == nil || receipt != nil || mode != "unavailable" && !observed {
				t.Fatalf("scratch failure accepted: observed=%v receipt=%v error=%v", observed, receipt, err)
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation returned %v", err)
			}
			if len(host.events) != 0 || !reflect.DeepEqual(before, objectFiles(t, s)) {
				t.Fatal("scratch failure changed host or private files")
			}
			if entries, readErr := os.ReadDir(scratch); readErr != nil || len(entries) != 0 {
				t.Fatalf("verification scratch not removed: %v %v", entries, readErr)
			}
		})
	}
}

func TestInitialVerificationExternalTerms(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
