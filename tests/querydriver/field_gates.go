package querydriver

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/cucumber/godog"
)

func InitialiseFieldGates(ctx *godog.ScenarioContext) {
	ctx.Step(`^the active fuzz gate observes record decoding and plain-text analysis executions$`, fieldGateFuzz)
	ctx.Step(`^differential cross-build and asset gates observe every required execution and current assets$`, fieldGateRelease)
}

func fieldGateFuzz() error {
	cmd := exec.Command("make", "fuzz", "FUZZ_TIME=1s")
	cmd.Dir = "../.."
	raw, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("A-SC029-060 fuzz: %w\n%s", err, raw)
	}
	return checkFieldFuzzGate(string(raw))
}

func checkFieldFuzzGate(raw string) error {
	for _, tc := range []struct{ scope, target string }{{"format", "FuzzDecodeRecord"}, {"analysis", "FuzzAnalyseText"}} {
		start := "bash tools/run-harness.sh fuzz-" + tc.scope + " tests "
		if strings.Count(raw, start) != 1 {
			return fmt.Errorf("A-SC029-060 missing or duplicate %s command", tc.scope)
		}
		text := strings.SplitN(raw, start, 2)[1]
		if i := strings.Index(text, "bash tools/run-harness.sh "); i >= 0 {
			text = text[:i]
		}
		if !strings.Contains(text, "-fuzz '^"+tc.target+"$'") || !regexp.MustCompile(`(?m)^fuzz: .*execs: [1-9][0-9]*`).MatchString(text) || !regexp.MustCompile(`(?m)^PASS$`).MatchString(text) || !regexp.MustCompile(`(?m)^ok\s+gitea.local/rcarmo/tsuri/`+tc.scope+`\s+`).MatchString(text) {
			return fmt.Errorf("A-SC029-060 missing active fuzz execution %s", tc.target)
		}
	}
	return nil
}

func fieldGateRelease() error {
	for _, target := range []string{"differential", "cross-build", "assets"} {
		cmd := exec.Command("make", target)
		cmd.Dir = "../.."
		raw, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-061 %s: %w\n%s", target, err, raw)
		}
	}
	return nil
}
