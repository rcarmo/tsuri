package specseed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInventoryDriverFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, rejected string
	}{
		{"indexed error", `return fmt.Errorf("A-SC001-001: checked")`, ""},
		{"indexed literal", "return errors.New(`A-SC001-002: checked`)", ""},
		{"comment", "// A-SC999-001 is not a failure\nreturn nil", ""},
		{"synthetic report", `report := struct{ID string}{ID: "A-SC900-001"}; _ = report; return nil`, ""},
		{"non-error factory", `builder := struct{New func(string) error}{New: func(string) error { return nil }}; return builder.New("A-SC900-001")`, ""},
		{"foreign scenario", `return fmt.Errorf("A-SC999-001: failure")`, "A-SC999-001"},
		{"foreign assertion", `return errors.New("A-SC001-999: failure")`, "A-SC001-999"},
		{"escaped assertion", `return fmt.Errorf("\x41-SC999-001: failure")`, "A-SC999-001"},
		{"test fatal", `t.Fatalf("A-SC999-001: failure"); return nil`, "A-SC999-001"},
		{"test error", `t.Errorf("A-SC999-001: failure"); return nil`, "A-SC999-001"},
		{"raw literal", "return errors.New(`A-SC999-001: failure`)", "A-SC999-001"},
		{"malformed source", "not valid Go @", "driver.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, doc := fixture(t)
			save(t, root, doc)
			write(t, root, "specs/tsuri-release-assertions.json", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001","A-SC001-002"]}]}`)
			write(t, root, "tests/nested/driver.go", "//go:build bdd\n\npackage driver\nimport (\"fmt\"; \"errors\"; \"testing\")\nvar _ = fmt.Errorf; var _ = errors.New; var _ = (*testing.T).Fatalf\nfunc f(t *testing.T) error {\n"+tc.body+"\n}\n")
			_, err := Inventory(root)
			if tc.rejected == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.rejected) || !strings.Contains(err.Error(), "tests/nested/driver.go") {
				t.Fatalf("A-SC017-001 expected driver rejection for %s, got %v", tc.rejected, err)
			}
		})
	}
}

func TestInventoryDriverAliases(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"fmt alias", `package driver; import f "fmt"; func fail() error { return f.Errorf("A-SC999-001: failure") }`},
		{"errors alias", `package driver; import e "errors"; func fail() error { return e.New("A-SC999-001: failure") }`},
		{"testing alias", `package driver; import tt "testing"; func fail(t tt.TB) { t.Errorf("A-SC999-001: failure") }`},
		{"fmt dot", `package driver; import . "fmt"; func fail() error { return Errorf("A-SC999-001: failure") }`},
		{"errors dot", `package driver; import . "errors"; func fail() error { return New("A-SC999-001: failure") }`},
		{"testing dot", `package driver; import . "testing"; func fail(t *T) { t.Fatalf("A-SC999-001: failure") }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, doc := fixture(t)
			save(t, root, doc)
			write(t, root, "specs/tsuri-release-assertions.json", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001"]}]}`)
			write(t, root, "tests/driver.go", tc.source)
			if _, err := Inventory(root); err == nil || !strings.Contains(err.Error(), "A-SC999-001") {
				t.Fatalf("A-SC017-001 alias hid a named failure: %v", err)
			}
		})
	}
}

func TestInventoryDriverSymlink(t *testing.T) {
	for _, directory := range []bool{false, true} {
		name := "file"
		if directory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			root, doc := fixture(t)
			save(t, root, doc)
			write(t, root, "specs/tsuri-release-assertions.json", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001"]}]}`)
			outside := t.TempDir()
			target := filepath.Join(outside, "driver.go")
			if err := os.WriteFile(target, []byte("package outside\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if directory {
				target = outside
			}
			write(t, root, "tests/keep.go", "package driver\n")
			link := filepath.Join(root, "tests", "linked.go")
			if directory {
				link = filepath.Join(root, "tests", "linked")
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if _, err := Inventory(root); err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Fatalf("A-SC017-001 followed or ignored driver source symbolic link: %v", err)
			}
		})
	}
}
