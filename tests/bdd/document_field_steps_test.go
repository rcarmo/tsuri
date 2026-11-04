//go:build bdd

package bdd

import (
	"fmt"
	"os/exec"

	"github.com/cucumber/godog"
)

func initializeDocumentFieldSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^first-block word-count recording stays within two hundred thousand bytes and rejects conflicting lengths$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestMatcherWordCountReservation$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-069 word-count driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^forward-prefix matching packs ten thousand documents within eleven thousand allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestForwardPrefixPackedStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-070 forward-prefix driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^prefix surface factors preserve Unicode and variant rules within two hundred and fifty allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestPrefixSurfaceFactorReuse$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-071 prefix factor driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^overlapping phrase output packs ten thousand documents within five hundred allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^Test(PhrasePackedOutputStorage|PhrasePositionOverflow)$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-072 phrase output driver: %w\n%s", err, output)
		}
		return nil
	})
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
