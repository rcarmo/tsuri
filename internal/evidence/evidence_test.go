package evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryEvidence(t *testing.T) {
	recs, err := LoadAll(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 {
		t.Fatal("no evidence records")
	}
}

func fixtureRecord(t *testing.T) (string, Record) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, _ := digest(filepath.Join(root, "f.txt"))
	env := Environment{OSArch: "linux/amd64", Go: "go1.27.1", Runner: "godog"}
	rev := strings.Repeat("a", 40)
	rec := Record{Schema: schema, Scenario: "SC-900", Requirements: []string{"TSURI-002"}, Feature: "specs/features/x.feature", Runs: []Run{
		{Result: "failed", Revision: rev, Clean: true, Command: "make bdd", ExitCode: 1, Environment: env, Fixtures: map[string]string{"f.txt": sum}, Assertions: map[string]string{"A-SC900-001": "failed"}, Steps: Steps{Passed: 1, Failed: 1}},
		{Result: "passed", Revision: rev, Clean: true, Command: "make bdd", ExitCode: 0, Environment: env, Fixtures: map[string]string{"f.txt": sum}, Assertions: map[string]string{"A-SC900-001": "passed"}, Steps: Steps{Passed: 2}},
	}}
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
		change func(string, *Record)
		want   string
	}{
		"no red":            {func(_ string, r *Record) { r.Runs = r.Runs[1:] }, "failed run before"},
		"no green":          {func(_ string, r *Record) { r.Runs = r.Runs[:1] }, "failed run before"},
		"undefined red":     {func(_ string, r *Record) { r.Runs[0].Steps.Undefined = 1 }, "no undefined"},
		"red not assertion": {func(_ string, r *Record) { r.Runs[0].Assertions["A-SC900-001"] = "skipped" }, "no failed assertion"},
		"skipped green":     {func(_ string, r *Record) { r.Runs[1].Steps.Skipped = 1 }, "only passed steps"},
		"dirty tree":        {func(_ string, r *Record) { r.Runs[1].Clean = false }, "clean tree"},
		"short revision":    {func(_ string, r *Record) { r.Runs[1].Revision = "abc" }, "full commit"},
		"foreign assertion": {func(_ string, r *Record) { r.Runs[1].Assertions = map[string]string{"A-SC001-001": "passed"} }, "does not belong"},
		"stale fixture": {func(root string, _ *Record) {
			_ = os.WriteFile(filepath.Join(root, "f.txt"), []byte("y"), 0o644)
		}, "stale evidence"},
		"wrong schema": {func(_ string, r *Record) { r.Schema = "other" }, "schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root, rec := fixtureRecord(t)
			tc.change(root, &rec)
			_, err := Load(root, save(t, root, rec))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
