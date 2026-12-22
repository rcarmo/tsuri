package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	native "gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/web"
	"github.com/cucumber/godog"
	"net/http/httptest"
)

func exampleRun(t *testing.T, private, out, records string, dry bool) map[string]any {
	t.Helper()
	capture, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = capture
	err = run(context.Background(), private, out, records, "en", dry)
	os.Stdout = previous
	if err != nil {
		capture.Close()
		t.Fatal(err)
	}
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(capture.Name())
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return result
}
func exampleFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) && path == root {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[relative] = fmt.Sprintf("%x", sha256.Sum256(raw))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func exampleFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	return filepath.Join(root, "private"), filepath.Join(root, "public"), filepath.Join(root, "records.json")
}
func exampleRecords(t *testing.T, path, body string) {
	t.Helper()
	raw, err := json.Marshal([]Record{{Key: "a", URL: "/a", Title: "Heron", HTML: "<p>" + body + "</p>"}, {Key: "b", URL: "/b", Title: "Gull", HTML: "<p>the gull rests</p>"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestPublicEmbeddingIncremental(t *testing.T) {
	private, out, records := exampleFixture(t)
	exampleRecords(t, records, "the blue heron lands")
	first := exampleRun(t, private, out, records, false)
	if first["promoted"] != true {
		t.Fatal(first)
	}
	server := httptest.NewServer(web.Handler(out))
	defer server.Close()
	fetcher := web.Fetcher{Base: server.URL + "/", Client: server.Client()}
	if _, err := native.Verify(context.Background(), fetcher); err != nil {
		t.Fatal(err)
	}
	before := exampleFiles(t, out)
	exampleRecords(t, records, "the green heron rests")
	second := exampleRun(t, private, out, records, false)
	if second["promoted"] != true || second["counters"].(map[string]any)["DocumentsAnalysed"] != float64(1) {
		t.Fatal(second)
	}
	receipt := second["receipt"].(map[string]any)
	if receipt["revision"] != float64(2) {
		t.Fatal(receipt)
	}
	if _, err := native.Verify(context.Background(), fetcher); err != nil {
		t.Fatal(err)
	}
	runResp, err := native.Run(context.Background(), fetcher, native.Request{Text: "green", Profile: "en"})
	if err != nil || runResp.Total != 1 || len(runResp.Results) != 1 {
		t.Fatalf("search.Run: %+v %v", runResp, err)
	}
	engine, err := native.Open(context.Background(), fetcher)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := engine.Search(context.Background(), "green", "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("%v %v", hits, err)
	}
	if reflect.DeepEqual(before, exampleFiles(t, out)) {
		t.Fatal("changed record not published")
	}
	privateBefore, publicBefore := exampleFiles(t, private), exampleFiles(t, out)
	third := exampleRun(t, private, out, records, false)
	if third["unchanged"] != true || third["promoted"] != false {
		t.Fatal(third)
	}
	if !reflect.DeepEqual(privateBefore, exampleFiles(t, private)) || !reflect.DeepEqual(publicBefore, exampleFiles(t, out)) {
		t.Fatal("no-op changed stores")
	}
}
func TestPublicEmbeddingDry(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			private, out, records := exampleFixture(t)
			exampleRecords(t, records, "the blue heron lands")
			if initial {
				exampleRun(t, private, out, records, false)
			}
			privateBefore, publicBefore := exampleFiles(t, private), exampleFiles(t, out)
			exampleRecords(t, records, "the green heron rests")
			result := exampleRun(t, private, out, records, true)
			if result["promoted"] != false {
				t.Fatal(result)
			}
			if !reflect.DeepEqual(privateBefore, exampleFiles(t, private)) || !reflect.DeepEqual(publicBefore, exampleFiles(t, out)) {
				t.Fatal("dry run changed stores")
			}
		})
	}
}
func TestPublicEmbeddingScenarios(t *testing.T) {
	asserted := false
	done := func() error {
		if !asserted {
			return fmt.Errorf("consumer assertions did not execute")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "public-embedding", Options: &godog.Options{Format: "progress", Paths: []string{"specs"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			asserted = false
			return ctx, nil
		})
		s.Step(`^the embedding example publishes two record snapshots$`, func() error { asserted = t.Run("incremental", TestPublicEmbeddingIncremental); return done() })
		s.Step(`^the embedding example checks a changed record without publication$`, func() error { asserted = t.Run("dry", TestPublicEmbeddingDry); return done() })
		s.Step(`^only the changed record is analysed and the verified generation is committed$`, done)
		s.Step(`^the private and public snapshots remain byte-identical$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("consumer scenarios failed")
	}
}
