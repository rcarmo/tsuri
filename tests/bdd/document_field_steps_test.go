//go:build bdd

package bdd

import (
	"fmt"
	"os/exec"

	"github.com/cucumber/godog"
)

func initializeDocumentFieldSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^browser query dependencies exclude runtime regular expressions$`, func() error {
		command := exec.Command("go", "test", "./client", "-count=1", "-run", "^TestCoreHasNoHTTP$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-066 core dependency driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^dense field clause tracking stays within four million bytes without losing field matches$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldClauseTrackingStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-067 clause tracking driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^single-unit field ranking stays within two and a half million bytes$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldSingleUnitDirectStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-068 direct field ranking driver: %w\n%s", err, output)
		}
		return nil
	})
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
	ctx.Step(`^multi-unit ranking packs ten thousand documents within two hundred and fifty allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestRankPackedMultiUnitStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-073 multi-unit rank driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^multi-unit field ranking stays within one million nine hundred thousand bytes$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldMultiUnitDirectStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-074 multi-unit field driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^field candidate handoff uses at most one hundred allocations for ten thousand documents$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldCandidateRecordStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-075 candidate handoff driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^lazy title display extraction skips term analysis$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldDisplaySkipsTermAnalysis$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-065 lazy display driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^sparse cross-field clause ranking preserves full field frequencies within 512 KiB$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldSparseCrossClauseStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-064 field clause driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^sparse multi-unit ranking allocates only for the document intersection$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestRankSparseConjunctionStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-063 sparse rank driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^private field ranking uses at most eleven thousand allocations for ten thousand documents$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldRankSingleClauseBorrowsScratchCost$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-062 field rank allocation driver: %w\n%s", err, output)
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
