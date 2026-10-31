package evidence

import (
	"strings"
	"testing"
)

func TestEvidenceStepCounts(t *testing.T) {
	for _, result := range []string{"failed", "passed"} {
		base := Run{Result: result, Revision: strings.Repeat("a", 40), Clean: true, Command: "make test-focused",
			Environment: Environment{OSArch: "linux/amd64", Go: "go1.27.1", Runner: "go test"},
			Fixtures:    map[string]string{"fixture.txt": strings.Repeat("b", 64)}, Assertions: map[string]string{"A-SC001-001": result},
		}
		if result == "failed" {
			base.ExitCode = 1
			base.Steps = Steps{Passed: 1, Failed: 1, Skipped: 1}
		} else {
			base.Steps = Steps{Passed: 1}
		}
		t.Run(result, func(t *testing.T) {
			if err := checkRun("SC-001", &base); err != nil {
				t.Fatalf("valid counts rejected: %v", err)
			}
			for _, name := range []string{"passed", "failed", "skipped", "undefined", "pending", "cancellation"} {
				t.Run(name, func(t *testing.T) {
					run := base
					switch name {
					case "passed":
						run.Steps.Passed = -1
					case "failed":
						run.Steps.Failed = -1
					case "skipped":
						run.Steps.Skipped = -1
					case "undefined":
						run.Steps.Undefined = -1
					case "pending":
						run.Steps.Pending = -1
					case "cancellation":
						run.Steps.Undefined = -1
						run.Steps.Pending = 1
					}
					if err := checkRun("SC-001", &run); err == nil {
						t.Fatal("invalid counts accepted")
					}
					if passedSteps(run.Steps) {
						t.Fatal("invalid suite counts accepted")
					}
				})
			}
		})
	}
}
