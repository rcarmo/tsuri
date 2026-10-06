package publish

import (
	"context"
	"testing"
)

func TestQueryStatsPlanRejectsMissingDependency(t *testing.T) {
	p, sink, m := columnPlan(t, false)
	store, host, _ := newHost(t)
	stats := *m.Languages[0].QueryStats
	delete(p.Candidate.Inventory, stats.Path())
	kept := p.Uploads[:0]
	for _, u := range p.Uploads {
		if u.Path != stats.Path() {
			kept = append(kept, u)
		}
	}
	p.Uploads = kept
	if err := CheckPlan(p, sink, nil); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("missing stats plan: %v", err)
	}
	if _, _, err := Publish(context.Background(), store, host, p, sink, Options{DryRun: true}); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("missing stats dry-run: %v", err)
	}
}
