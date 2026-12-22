package evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryEvidence(t *testing.T) {
	if _, err := LoadAll(filepath.Join("..", "..")); err != nil {
		t.Fatal(err)
	}
}

func fixtureRecord(t *testing.T) (string, Record) {
	t.Helper()
	root := t.TempDir()
	env := Environment{OSArch: "linux/arm64", Go: "go1.27.3", Runner: "godog"}
	rev := strings.Repeat("a", 40)
	rec := Record{
		Schema:       Schema,
		Scenario:     "SC-900",
		Requirements: []string{"TSURI-002"},
		Feature:      "specs/features/x.feature",
		Runs: []Run{
			{Result: "failed", Revision: rev, Clean: true, Command: "make bdd", ExitCode: 1, Environment: env, Steps: Steps{Passed: 1, Failed: 1}},
			{Result: "passed", Revision: rev, Clean: true, Command: "make bdd", ExitCode: 0, Environment: env, Steps: Steps{Passed: 2}},
		},
	}
	return root, rec
}

func save(t *testing.T, root string, rec Record) string {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, rec.Scenario+".json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidRecord(t *testing.T) {
	root, rec := fixtureRecord(t)
	if _, err := Load(root, save(t, root, rec)); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidRecords(t *testing.T) {
	cases := map[string]struct {
		change func(*Record)
		want   string
	}{
		"no red":         {func(r *Record) { r.Runs = r.Runs[1:] }, "failed run before"},
		"no green":       {func(r *Record) { r.Runs = r.Runs[:1] }, "failed run before"},
		"undefined red":  {func(r *Record) { r.Runs[0].Steps.Undefined = 1 }, "no undefined"},
		"skipped green":  {func(r *Record) { r.Runs[1].Steps.Skipped = 1 }, "only passed steps"},
		"dirty tree":     {func(r *Record) { r.Runs[1].Clean = false }, "clean tree"},
		"short revision": {func(r *Record) { r.Runs[1].Revision = "abc" }, "full commit"},
		"empty command":  {func(r *Record) { r.Runs[1].Command = " " }, "command and toolchain"},
		"missing runner": {func(r *Record) { r.Runs[1].Environment.Runner = "" }, "command and toolchain"},
		"wrong schema":   {func(r *Record) { r.Schema = "tsuri-evidence-v1" }, "schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root, rec := fixtureRecord(t)
			tc.change(&rec)
			_, err := Load(root, save(t, root, rec))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
