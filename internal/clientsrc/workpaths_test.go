package clientsrc

import (
	"path/filepath"
	"testing"
)

func TestRequireWorkPath(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "work", "tsuri", "worktrees", "123")
	for _, test := range []struct {
		output string
		valid  bool
	}{
		{filepath.Join(root, "runs", "report.json"), true},
		{root, false},
		{filepath.Join(root, "..", "report.json"), false},
		{root + "-other/report.json", false},
	} {
		if err := RequireWorkPath(root, test.output); (err == nil) != test.valid {
			t.Errorf("%q: %v", test.output, err)
		}
	}
}
