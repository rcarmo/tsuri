package build

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/state"
)

func TestInputsConcurrentOwnership(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	d := document(t, "a")
	input := ChangeSet{Changes: []Change{{Upsert: &d}}}
	expected, err := Fingerprint(state.Config{}, d)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 16)
	for range 16 {
		go func() {
			for range 50 {
				got, err := Normalise(input)
				if err != nil {
					results <- err
					return
				}
				got.Changes[0].Upsert.Extraction.Fields.Filters["tag"][0] = "private mutation"
				fingerprint, err := Fingerprint(state.Config{}, d)
				if err != nil || fingerprint != expected {
					results <- fmt.Errorf("concurrent fingerprint changed: %s, %v", fingerprint, err)
					return
				}
			}
			results <- nil
		}()
	}
	for range 16 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func FuzzNormalise(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add("+a\n+b\n-a\n+a", true)
	f.Add("z\na\nz\n-b\n+a", false)
	f.Add("+café\n-東京\n+東京\n-café", true)
	f.Fuzz(func(t *testing.T, input string, complete bool) {
		if len(input) > 8192 || !utf8.ValidString(input) {
			t.Skip()
		}
		changes := ChangeSet{Complete: complete}
		oracle := make(map[string]bool)
		for _, line := range strings.Split(input, "\n") {
			removal := strings.HasPrefix(line, "-")
			key := strings.TrimPrefix(strings.TrimPrefix(line, "-"), "+")
			if key == "" {
				continue
			}
			oracle[key] = !removal
			change := Change{Remove: key}
			if !removal {
				change = Change{Upsert: &Document{SourceKey: key, URL: "/" + key, Extraction: analysis.Extraction{Profile: analysis.TextProfile}}}
			}
			changes.Changes = append(changes.Changes, change)
		}
		got, err := Normalise(changes)
		if err != nil {
			t.Fatal(err)
		}
		if got.Complete != complete || len(got.Changes) != len(oracle) {
			t.Fatal("normalisation changed completeness or winners")
		}
		previous := ""
		for _, change := range got.Changes {
			key := change.Remove
			if change.Upsert != nil {
				key = change.Upsert.SourceKey
			}
			if key <= previous || oracle[key] != (change.Upsert != nil) {
				t.Fatal("wrong ordering or winner")
			}
			previous = key
			delete(oracle, key)
		}
		if len(oracle) != 0 {
			t.Fatal("missing keys")
		}
		again, err := Normalise(got)
		if err != nil || !reflect.DeepEqual(got, again) {
			t.Fatal("normalisation is not idempotent", err)
		}
	})
}
