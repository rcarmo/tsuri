package querydriver

import (
	"strings"
	"testing"
)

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
