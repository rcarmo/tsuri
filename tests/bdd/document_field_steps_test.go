//go:build bdd

package bdd

import (
	"fmt"
	"os/exec"

	"github.com/cucumber/godog"
)

func initializeDocumentFieldSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^differential, cross-build and asset gates execute their declared checks$`, func() error {
		for _, target := range []string{"differential", "cross-build", "assets"} {
			command := exec.Command("make", target)
			command.Dir = "../.."
			output, err := command.CombinedOutput()
			if err != nil {
				return fmt.Errorf("A-SC029-061 %s gate: %w\n%s", target, err, output)
			}
		}
		return nil
	})
	ctx.Step(`^the active fuzz gate exercises record decoding and plain-text analysis$`, func() error {
		command := exec.Command("make", "fuzz", "FUZZ_TIME=1x")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-060 active fuzz gate: %w\n%s", err, output)
		}
		return nil
	})
}
