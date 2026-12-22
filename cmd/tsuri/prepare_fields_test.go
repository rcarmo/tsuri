package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareCLIFields(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "site")
	private := filepath.Join(root, "private")
	public := filepath.Join(root, "public")
	if err := os.Mkdir(site, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "a.html"), []byte(`<html lang="en"><head><title>Heron</title><meta data-tsuri-meta="description:lagoon"></head><body>fishing river</body></html>`), 0600); err != nil {
		t.Fatal(err)
	}

	base := []string{"--state", private, "--index-dir", public, "--site", site}
	args := append([]string{"prepare"}, base...)
	args = append(args, "--metadata", "description")
	p, code := cli(t, args...)
	if code != "" {
		t.Fatalf("prepare %v %s", p, code)
	}
	result, code := cli(t, "publish", "--state", private, "--index-dir", public)
	if code != "" {
		t.Fatalf("publish %v", result)
	}
	for q, expectedField := range map[string]string{"heron": "title", "lagoon": "meta:description", "fishing": "body"} {
		hits, code := cli(t, "search", "--index-dir", public, q)
		if code != "" || hits["total"] != float64(1) {
			t.Fatalf("%s %v", q, hits)
		}
		hit := hits["results"].([]any)[0].(map[string]any)
		fields := hit["fields"].([]any)
		if len(fields) != 1 || fields[0].(map[string]any)["field"] != expectedField || len(fields[0].(map[string]any)["highlights"].([]any)) == 0 {
			t.Fatalf("missing field-local display for %q: %v", q, hit)
		}
		if expectedField != "body" && (len(hit["positions"].([]any)) != 0 || len(hit["highlights"].([]any)) != 0) {
			t.Fatalf("fabricated body coordinates for %q: %v", q, hit)
		}
	}
	repeat, code := cli(t, args...)
	if code != "" {
		t.Fatalf("repeat %v", repeat)
	}
	// Omitting metadata selection preserves the published configuration.
	if _, code := cli(t, append([]string{"prepare"}, base...)...); code != "" {
		t.Fatalf("preserve fields: %s", code)
	}
	for _, flags := range [][]string{{"--fields"}, {"--metadata", "description", "--metadata", "description"}, {"--metadata", "description,description"}, {"--metadata", "title"}} {
		if _, code := cli(t, append(append([]string{"prepare"}, base...), flags...)...); code != codeUsage {
			t.Fatalf("duplicate flags: %s", code)
		}
	}
	invalid := append([]string{"prepare"}, base...)
	invalid = append(invalid, "--metadata", "")
	if _, got := cli(t, invalid...); got != "config_change_requires_complete" {
		t.Fatalf("metadata change needs complete input: %v", got)
	}
	layoutSuccess(t, append(invalid, "--complete")...)
	layoutSuccess(t, "publish", "--state", private, "--index-dir", public)
	if hits, code := cli(t, "search", "--index-dir", public, "lagoon"); code != "" || hits["total"] != float64(0) {
		t.Fatalf("cleared metadata still matches: %v %s", hits, code)
	}
}
