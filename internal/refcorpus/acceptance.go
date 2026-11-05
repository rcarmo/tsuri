package refcorpus

import (
	"context"
	"fmt"
)

// LayoutBudget specifies independently ratified limits for one measurement.
type LayoutBudget struct {
	Schema, Status, Reviewer, Date                          string
	CorpusDigest, BinaryDigest                              string
	ManifestBytes, QueryRequests, DataRequests, EditObjects int64
	EditBytes                                               int64
}

func invalidAcceptance(message string) error { return fmt.Errorf("refcorpus acceptance: %s", message) }

// ValidateR65k checks captured measurement inputs against ratified limits.
func ValidateR65k(ctx context.Context, report MetricsReport, budget LayoutBudget, work, binary, corpusDigest string) error {
	return invalidAcceptance("acceptance validation is incomplete")
}
