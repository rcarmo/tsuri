package querydriver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"github.com/cucumber/godog"
)

func InitialiseFieldStorage(ctx *godog.ScenarioContext) {
	ctx.Step(`^canonical posting assembly preserves all ten thousand occurrences within four MiB$`, fieldStorageDense)
	ctx.Step(`^document analysis preserves 300 plain-word tokens within 96 KiB$`, fieldStorageAnalysis)
	ctx.Step(`^canonical posting rows reserve exactly the distinct document count$`, fieldStorageDistinct)
	ctx.Step(`^title-only preparation assembles changed title postings and retains exact body and metadata postings$`, fieldStorageTitle)
	ctx.Step(`^exact retained posting comparison allocates no temporary maps$`, fieldStorageComparison)
	ctx.Step(`^canonical input normalisation owns 300 scalar tokens and anchors within one hundred allocations$`, fieldStorageScalar)
	ctx.Step(`^lazy title display extraction preserves 300 token coordinates within five hundred allocations$`, fieldStorageDisplay)
	ctx.Step(`^browser query dependencies exclude HTTP TLS and runtime regular expressions$`, fieldStorageDependencies)
	ctx.Step(`^canonical two-field single-clause ranking preserves ten thousand exact results within eleven thousand allocations$`, fieldRankDense)
	ctx.Step(`^canonical sparse conjunction ranking preserves complete frequencies within one hundred allocations$`, fieldRankSparse)
	ctx.Step(`^canonical sparse cross-field ranking preserves complete frequencies and owned local coordinates within 512 KiB$`, fieldRankCross)
	ctx.Step(`^canonical two-field candidate ranking preserves all matches within four million bytes$`, fieldCandidateDense)
	ctx.Step(`^canonical single-field candidate ranking preserves exact scores within two and a half million bytes$`, fieldCandidateSingle)
	ctx.Step(`^canonical multi-clause candidate ranking packs ten thousand documents within two hundred and fifty allocations$`, fieldCandidateMultiAlloc)
	ctx.Step(`^canonical multi-clause single-field candidate ranking stays within one million nine hundred thousand bytes$`, fieldCandidateMultiBytes)
	ctx.Step(`^canonical candidate handoff and selection use at most one hundred allocations for ten thousand documents$`, fieldCandidateHandoff)
	ctx.Step(`^canonical first-block word-count recording stays within two hundred thousand bytes and preserves conflicting lengths$`, fieldMatcherLengths)
	ctx.Step(`^canonical forward-prefix matching preserves ten thousand holders within eleven thousand allocations$`, fieldMatcherForward)
	ctx.Step(`^canonical prefix surface factors preserve Unicode and variant vectors within two hundred and fifty allocations$`, fieldMatcherFactors)
	ctx.Step(`^canonical overlapping phrase output preserves ten thousand holders within five hundred allocations$`, fieldMatcherPhrase)
}

func fieldMatcherLengths() error {
	return fieldStorageRun("A-SC029-069", "./search", "TestMatcherWordCountReservation")
}
func fieldMatcherForward() error {
	return fieldStorageRun("A-SC029-070", "./search", "TestForwardPrefixPackedStorage")
}
func fieldMatcherFactors() error {
	return fieldStorageRun("A-SC029-071", "./search", "TestPrefixSurfaceFactorReuse")
}
func fieldMatcherPhrase() error {
	for _, name := range []string{"TestPhrasePackedOutputStorage", "TestPhrasePositionOverflow"} {
		if err := fieldStorageRun("A-SC029-072", "./search", name); err != nil {
			return err
		}
	}
	return nil
}

func fieldCandidateDense() error {
	return fieldStorageRun("A-SC029-067", "./search", "TestFieldClauseTrackingStorage")
}
func fieldCandidateSingle() error {
	return fieldStorageRun("A-SC029-068", "./search", "TestFieldSingleUnitDirectStorage")
}
func fieldCandidateMultiAlloc() error {
	return fieldStorageRun("A-SC029-073", "./search", "TestRankPackedMultiUnitStorage")
}
func fieldCandidateMultiBytes() error {
	return fieldStorageRun("A-SC029-074", "./search", "TestFieldMultiUnitDirectStorage")
}
func fieldCandidateHandoff() error {
	return fieldStorageRun("A-SC029-075", "./search", "TestFieldCandidateRecordStorage")
}

func fieldRankDense() error {
	return fieldStorageRun("A-SC029-062", "./search", "TestFieldRankSingleClauseBorrowsScratchCost")
}
func fieldRankSparse() error {
	return fieldStorageRun("A-SC029-063", "./search", "TestRankSparseConjunctionStorage")
}
func fieldRankCross() error {
	return fieldStorageRun("A-SC029-064", "./search", "TestFieldSparseCrossClauseStorage")
}
func fieldStorageDense() error {
	return fieldStorageRun("A-SC029-054", "./index", "TestPostingAssemblyStorage")
}
func fieldStorageAnalysis() error {
	return fieldStorageRun("A-SC029-055", "./analysis", "TestDocumentAnalysisAllocation")
}
func fieldStorageDistinct() error {
	return fieldStorageRun("A-SC029-056", "./index", "TestPostingDistinctDocumentStorage")
}

func fieldStorageTitle() error {
	return fieldStorageRun("A-SC029-057", "./tests/querydriver", "TestFieldTitlePostingAssembly")
}
func fieldStorageComparison() error {
	return fieldStorageRun("A-SC029-058", "./index", "TestRetainedPostingComparison")
}
func fieldStorageScalar() error {
	return fieldStorageRun("A-SC029-059", "./build", "TestNormaliseScalarStorage")
}

func fieldStorageDisplay() error {
	return fieldStorageRun("A-SC029-065", "./search", "TestFieldDisplaySkipsTermAnalysis")
}
func fieldStorageDependencies() error {
	return fieldStorageRun("A-SC029-066", "./client", "TestCoreHasNoHTTP")
}

func fieldStorageRun(id, pkg, name string) error {
	cmd := exec.Command("go", "test", pkg, "-count=1", "-json", "-run", "^"+name+"$")
	cmd.Dir = "../.."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s native storage check: %w\n%s%s", id, err, raw, stderr.Bytes())
	}
	if err := checkFieldStorageRun(id, pkg, name, raw); err != nil {
		return fmt.Errorf("%w\n%s", err, raw)
	}
	return nil
}

// checkFieldStorageRun admits the required native test's complete event stream.
func checkFieldStorageRun(id, pkg, name string, output []byte) error {
	invalid := func() error {
		return fmt.Errorf("%s missing, skipped, failed or unordered native storage execution %s/%s", id, pkg, name)
	}
	path := "gitea.local/rcarmo/tsuri/" + strings.TrimPrefix(pkg, "./")
	started, passed, done := false, false, false
	children := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var event struct{ Action, Package, Test string }
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Package != path || done {
			return invalid()
		}
		if strings.HasPrefix(event.Test, name+"/") {
			if !started || passed {
				return invalid()
			}
			complete, exists := children[event.Test]
			switch event.Action {
			case "run":
				if exists {
					return invalid()
				}
				children[event.Test] = false
			case "pass":
				if !exists || complete {
					return invalid()
				}
				children[event.Test] = true
			case "output":
			default:
				return invalid()
			}
			continue
		}
		if event.Test != "" {
			if event.Test != name {
				return invalid()
			}
			switch event.Action {
			case "run":
				if started {
					return invalid()
				}
				started = true
			case "pass":
				if !started || passed {
					return invalid()
				}
				for _, complete := range children {
					if !complete {
						return invalid()
					}
				}
				passed = true
			case "output":
			default:
				return invalid()
			}
		} else {
			switch event.Action {
			case "start", "output":
			case "pass":
				if !started || !passed {
					return invalid()
				}
				done = true
			default:
				return invalid()
			}
		}
	}
	if scanner.Err() != nil || !done {
		return invalid()
	}
	return nil
}
