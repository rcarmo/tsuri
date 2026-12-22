package querydriver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func storageTestEvents(actions ...string) []byte {
	var b strings.Builder
	for _, a := range actions {
		e := map[string]string{"Action": a, "Package": "gitea.local/rcarmo/tsuri/index"}
		if a != "package-pass" {
			e["Test"] = "TestPostingAssemblyStorage"
		} else {
			e["Action"] = "pass"
		}
		raw, _ := json.Marshal(e)
		fmt.Fprintln(&b, string(raw))
	}
	return []byte(b.String())
}
func TestFieldStorageExecutionMismatches(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"empty", nil}, {"malformed", []byte("not json\n")},
		{"no-tests", storageTestEvents("package-pass")},
		{"unstarted", storageTestEvents("pass", "package-pass")},
		{"unfinished", storageTestEvents("run", "package-pass")},
		{"skipped", storageTestEvents("run", "skip", "package-pass")},
		{"failed", storageTestEvents("run", "fail", "package-pass")},
		{"no-package-end", storageTestEvents("run", "pass")},
		{"pass-before-run", storageTestEvents("pass", "run", "package-pass")},
		{"duplicate-run", storageTestEvents("run", "run", "pass", "package-pass")},
		{"duplicate-pass", storageTestEvents("run", "pass", "pass", "package-pass")},
		{"late-output", storageTestEvents("run", "pass", "package-pass", "output")},
		{"wrong-package", []byte(strings.ReplaceAll(string(storageTestEvents("run", "pass", "package-pass")), "/index", "/analysis"))},
		{"wrong-test", []byte(strings.ReplaceAll(string(storageTestEvents("run", "pass", "package-pass")), "TestPostingAssemblyStorage", "TestUnrelated"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkFieldStorageRun("A-SC029-054", "./index", "TestPostingAssemblyStorage", tc.raw)
			if err == nil || !strings.Contains(err.Error(), "A-SC029-054") {
				t.Fatalf("accepted invalid execution%s: %v", tc.name, err)
			}
		})
	}
	if err := checkFieldStorageRun("A-SC029-054", "./index", "TestPostingAssemblyStorage", storageTestEvents("run", "output", "pass", "package-pass")); err != nil {
		t.Fatal(err)
	}
	for _, actions := range [][]string{{"run", "skip"}, {"run", "fail"}, {"run"}, {"pass"}, {"run", "run", "pass"}, {"run", "pass", "pass"}} {
		raw := storageTestEvents("run")
		for _, action := range actions {
			child := strings.ReplaceAll(string(storageTestEvents(action)), `"Test":"TestPostingAssemblyStorage"`, `"Test":"TestPostingAssemblyStorage/child"`)
			raw = append(raw, child...)
		}
		raw = append(raw, storageTestEvents("pass", "package-pass")...)
		if err := checkFieldStorageRun("A-SC029-054", "./index", "TestPostingAssemblyStorage", raw); err == nil {
			t.Fatalf("accepted invalid child execution%v", actions)
		}
	}
	child := strings.ReplaceAll(string(storageTestEvents("run", "pass")), `"Test":"TestPostingAssemblyStorage"`, `"Test":"TestPostingAssemblyStorage/child"`)
	raw := append(storageTestEvents("run"), []byte(child)...)
	raw = append(raw, storageTestEvents("pass", "package-pass")...)
	if err := checkFieldStorageRun("A-SC029-054", "./index", "TestPostingAssemblyStorage", raw); err != nil {
		t.Fatal(err)
	}
}
