package publish

import (
	"context"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func TestSavedPlanPublicationBoundary(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, doc, options := preparedEnvelope(t)
	reopen := func(p *build.Plan) *build.Plan {
		raw, err := build.EncodePlan(p)
		if err != nil {
			t.Fatal(err)
		}
		restored, err := build.DecodePlan(ctx, s, raw)
		if err != nil {
			t.Fatal(err)
		}
		return restored
	}
	p = reopen(p)
	if err := CheckPlan(ctx, s, p); err != nil {
		t.Fatalf("restored initial delta: %v", err)
	}
	fixtureCommit(t, s, p)
	doc.URL = "/changed"
	p, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, options)
	if err != nil {
		t.Fatal(err)
	}
	p = reopen(p)
	if err := CheckPlan(ctx, s, p); err != nil {
		t.Fatalf("restored incremental delta: %v", err)
	}
	// Persistence cannot certify a forged logical delta even when its pointer
	// and canonical immutable additions still match the prepared store.
	p.Changes.Changes[0].Upsert.URL = "/forged"
	p = reopen(p)
	if err := CheckPlan(ctx, s, p); state.CodeOf(err) != "invalid_plan" {
		t.Fatalf("forged reopened change should fail delta verification: %v", err)
	}
}
