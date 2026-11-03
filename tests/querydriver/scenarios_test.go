//go:build bdd

package querydriver

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

func TestIndexScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "canonical-index", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseIndex(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, Tags: "@SC-026", Paths: []string{filepath.Join("..", "..", "specs/features/index.feature")}}}
	if suite.Run() != 0 {
		t.Fatal("canonical index scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios, want one", selected)
	}
}

func TestDefectScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "malformed-public-objects", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseDefects(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, Tags: "@SC-005", Paths: []string{filepath.Join("..", "..", "specs/features/tsuri-acceptance.feature")}}}
	if suite.Run() != 0 {
		t.Fatal("malformed public object scenario failed")
	}
	if selected != 7 {
		t.Fatalf("selected %d examples, want seven", selected)
	}
}

func TestDeletionScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "deletion-root", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseDeletion(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, Tags: "@SC-009", Paths: []string{filepath.Join("..", "..", "specs/features/tsuri-acceptance.feature")}}}
	if suite.Run() != 0 {
		t.Fatal("deletion scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d deletion scenarios, want one", selected)
	}
}

func TestRetentionScenario(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	selected := 0
	suite := godog.TestSuite{Name: "retention-root-bdd", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseRetention(ctx, root)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, Tags: "@SC-010", Paths: []string{filepath.Join(root, "specs/features/tsuri-acceptance.feature")}}}
	if status := suite.Run(); status != 0 {
		t.Fatalf("retention BDD exited %d", status)
	}
	if selected != 1 {
		t.Fatalf("selected %d retention scenarios, want one", selected)
	}
}

func TestDifferentialQueryScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{Name: "differential-query", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseDifferential(ctx, filepath.Join("..", ".."))
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "tsuri-acceptance.feature")}, Tags: "@SC-011", Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("differential-query scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d differential-query scenarios, want one", selected)
	}
}

func TestSurfaceQueryScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{
		Name: "surface-query",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			InitialiseSurface(ctx, filepath.Join("..", ".."))
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "tsuri-acceptance.feature")},
			Tags: "@SC-021", Strict: true, TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("surface-query scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d surface-query scenarios, want one", selected)
	}
}

func TestFilterQueryScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{
		Name: "filter-query",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			InitialiseFilters(ctx, filepath.Join("..", ".."))
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "query.feature")},
			Tags: "@SC-027", Strict: true, TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("filter-query scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d filter-query scenarios, want one", selected)
	}
}

func TestCompactQueryScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{
		Name: "compact-query",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			Initialise(ctx)
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "query.feature")},
			Tags: "@SC-030", Strict: true, TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("compact-query scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d compact-query scenarios, want one", selected)
	}
}
