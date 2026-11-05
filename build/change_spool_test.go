package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestChangeSpoolWinnersAndOwnership(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	spool, err := NewChangeSpool(root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	old := document(t, "z")
	old.URL = ""
	first := document(t, "a")
	first.Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"z", "a", "z"}}}
	original := first
	last := document(t, "z")
	input := ChangeSet{Complete: true, Changes: []Change{{Upsert: &old}, {Upsert: &first}, {Remove: "ignored"}, {Upsert: &last}, {Remove: "ignored"}}}
	want, err := Normalise(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range input.Changes {
		if err := spool.Append(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	first.URL = "/changed-after-append"
	first.Extraction.Fields.Filters["tag"][0] = "mutated"
	walk := func() []Change {
		t.Helper()
		var got []Change
		if err := spool.Walk(ctx, func(c Change) error { got = append(got, c); return nil }); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := spool.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	got := walk()
	if !reflect.DeepEqual(got, want.Changes) {
		t.Fatalf("changes differ from Normalise: %#v %#v", got, want.Changes)
	}
	if got[0].Upsert.URL != original.URL {
		t.Fatal("append did not snapshot input")
	}
	got[0].Upsert.Extraction.Fields.Filters["tag"][0] = "caller mutation"
	if !reflect.DeepEqual(walk(), want.Changes) {
		t.Fatal("walk shared data across reads")
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("scratch cleanup: %v %v", entries, err)
	}
}

func TestChangeSpoolFailureAndCancellation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	marker := filepath.Join(root, "keep")
	if err := os.WriteFile(marker, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("duplicate winner URL", func(t *testing.T) {
		s, err := NewChangeSpool(root, false)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		a, b := document(t, "a"), document(t, "b")
		b.URL = a.URL
		for _, c := range []Change{{Upsert: &a}, {Upsert: &b}} {
			if err := s.Append(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Seal(ctx); err == nil {
			t.Fatal("accepted duplicate URL")
		}
		if err := s.Walk(ctx, func(Change) error { t.Fatal("walked rejected input"); return nil }); err == nil {
			t.Fatal("accepted rejected spool")
		}
	})
	t.Run("invalid winning document", func(t *testing.T) {
		s, err := NewChangeSpool(root, false)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := document(t, "a")
		d.URL = ""
		if err := s.Append(ctx, Change{Upsert: &d}); err != nil {
			t.Fatal(err)
		}
		if err := s.Seal(ctx); err == nil {
			t.Fatal("accepted invalid winning document")
		}
	})
	t.Run("truncated scratch", func(t *testing.T) {
		s, err := NewChangeSpool(root, false)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := document(t, "a")
		if err := s.Append(ctx, Change{Upsert: &d}); err != nil {
			t.Fatal(err)
		}
		if err := s.file.Truncate(9); err != nil {
			t.Fatal(err)
		}
		if err := s.Seal(ctx); err == nil {
			t.Fatal("accepted truncated scratch")
		}
		if err := s.Walk(ctx, func(Change) error { return nil }); err == nil {
			t.Fatal("walked truncated scratch")
		}
	})
	t.Run("cancellation and callback", func(t *testing.T) {
		s, err := NewChangeSpool(root, false)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		d := document(t, "a")
		if err := s.Append(ctx, Change{Upsert: &d}); err != nil {
			t.Fatal(err)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := s.Seal(cancelled); !errors.Is(err, context.Canceled) {
			t.Fatalf("seal: %v", err)
		}
		if err := s.Walk(ctx, func(Change) error { return nil }); err == nil {
			t.Fatal("cancelled seal exposed rows")
		}
		if err := s.Seal(ctx); err != nil {
			t.Fatal(err)
		}
		sentinel := errors.New("visitor")
		if err := s.Walk(ctx, func(Change) error { return sentinel }); !errors.Is(err, sentinel) {
			t.Fatalf("callback: %v", err)
		}
		if err := s.Walk(cancelled, func(Change) error { t.Fatal("cancelled walk called visitor"); return nil }); !errors.Is(err, context.Canceled) {
			t.Fatalf("walk: %v", err)
		}
	})
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("removed unrelated scratch", err)
	}
}
