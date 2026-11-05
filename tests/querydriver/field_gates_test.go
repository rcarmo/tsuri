package querydriver

import (
	"os/exec"
	"strings"
	"testing"
)

func TestFieldFuzzCommandsDisableInheritedJSON(t *testing.T) {
	// Inspect the exact Make commands without launching either fuzz target.
	cmd := exec.Command("make", "--no-print-directory", "-n", "fuzz", "GO=go-json-wrapper")
	cmd.Dir = "../.."
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fuzz command inspection: %v\n%s", err, raw)
	}
	for _, scope := range []string{"format", "analysis"} {
		prefix := "bash tools/run-harness.sh fuzz-" + scope + " tests "
		commands := 0
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, prefix) {
				commands++
				if !strings.Contains(line, "go-json-wrapper test ./"+scope+" -json=false ") {
					t.Fatalf("A-SC029-060 fuzz %s must disable inherited JSON output: %s", scope, line)
				}
			}
		}
		if commands != 1 {
			t.Fatalf("A-SC029-060 fuzz %s commands=%d; want 1", scope, commands)
		}
	}
}

func TestFieldFuzzGateExecution(t *testing.T) {
	one := func(scope, target string) string {
		return "bash tools/run-harness.sh fuzz-" + scope + " tests go test ./" + scope + " -fuzz '^" + target + "$'\nfuzz: elapsed:1s, execs: 23 (23/sec)\nPASS\nok gitea.local/rcarmo/tsuri/" + scope + " 1.0s\n"
	}
	good := one("format", "FuzzDecodeRecord") + one("analysis", "FuzzAnalyseText")
	if err := checkFieldFuzzGate(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", one("format", "FuzzDecodeRecord"), strings.ReplaceAll(good, "execs: 23", "execs: 0"), strings.ReplaceAll(good, "execs: 23", "gathering baseline coverage: 1/5 completed"), strings.ReplaceAll(good, "PASS", "FAIL"), strings.ReplaceAll(good, "FuzzAnalyseText", "FuzzAbsent"), strings.ReplaceAll(good, "ok gitea.local/rcarmo/tsuri/analysis", "ok other"), good + one("analysis", "FuzzAnalyseText")} {
		if checkFieldFuzzGate(bad) == nil {
			t.Fatal("A-SC029-060 admitted absent active fuzzing")
		}
	}
}
