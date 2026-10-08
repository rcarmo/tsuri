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

	base := []string{"--state", private, "--site", site}
	args := append([]string{"prepare"}, base...)
	args = append(args, "--fields", "--metadata", "description")
	p, code := cli(t, args...)
	if code != "" {
		t.Fatalf("prepare %v %s", p, code)
	}
	result, code := cli(t, "publish", "--state", private, "--out", public)
	if code != "" {
		t.Fatalf("publish %v", result)
	}
	for _, q := range []string{"heron", "lagoon", "fishing"} {
		hits, code := cli(t, "search", "--out", public, q)
		if code != "" || hits["total"] != float64(1) {
			t.Fatalf("%s %v", q, hits)
		}
	}
	repeat, code := cli(t, args...)
	if code != "" {
		t.Fatalf("repeat %v", repeat)
	}
	// Omitting the opt-in flags must preserve an already-published selection.
	if _, code := cli(t, append([]string{"prepare"}, base...)...); code != "" {
		t.Fatalf("preserve fields: %s", code)
	}
	for _, flags := range [][]string{{"--fields", "--fields"}, {"--fields", "--metadata", "description", "--metadata", "description"}} {
		if _, code := cli(t, append(append([]string{"prepare"}, base...), flags...)...); code != codeUsage {
			t.Fatalf("duplicate flags: %s", code)
		}
	}
	invalid := append([]string{"prepare"}, base...)
	invalid = append(invalid, "--metadata", "description")
	if _, got := cli(t, invalid...); got != codeUsage {
		t.Fatalf("metadata without fields %v", got)
	}
}
