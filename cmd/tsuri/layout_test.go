package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	layoutbuild "gitea.local/rcarmo/tsuri/internal/rewrite/build"
	layoutsearch "gitea.local/rcarmo/tsuri/internal/rewrite/search"
	layoutstate "gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func layoutInventory(t testing.TB, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == root {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		files[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func layoutDirs(t testing.TB) (site, private, out string) {
	t.Helper()
	base := t.TempDir()
	return filepath.Join(base, "site"), filepath.Join(base, "private"), filepath.Join(base, "public")
}
func layoutHTML(title, body string) string {
	return `<html lang="en"><head><title>` + title + `</title></head><body>` + body + `</body></html>`
}

type layoutTestFetcher string

func (f layoutTestFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(string(f), filepath.FromSlash(path)))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit+1))
}

func layoutSuccess(t *testing.T, args ...string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := dispatch(context.Background(), args, &out); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestLayoutPreparePublish(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"index.html": layoutHTML("Heron", "heron lands")})
	result := layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site, "--complete")
	if result["unchanged"] != false {
		t.Fatal(result)
	}
	if len(layoutInventory(t, out)) != 0 {
		t.Fatal("prepare wrote public output")
	}
	raw, err := os.ReadFile(filepath.Join(private, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"schema":"tsuri-plan-2"`)) {
		t.Fatal("not the canonical plan handoff")
	}
	store, err := layoutstate.Open(private, out)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := layoutbuild.DecodePlan(context.Background(), store, raw)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Pointer.Revision != 1 {
		t.Fatal("wrong candidate")
	}
	published := layoutSuccess(t, "publish", "--state", private, "--out", out)
	if published["receipt"] == nil {
		t.Fatal("missing verified receipt")
	}
	root, err := store.Root(context.Background())
	if err != nil || root == nil {
		t.Fatalf("uncommitted: %v", err)
	}
	candidate, err := store.Candidate(context.Background())
	if err != nil || candidate != nil {
		t.Fatalf("candidate not consumed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(private, "plan.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("consumed plan still exists: %v", err)
	}
	engine, err := layoutsearch.Open(context.Background(), layoutTestFetcher(out))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := engine.Search(context.Background(), "heron", "en")
	if err != nil || len(hits) != 1 {
		t.Fatalf("native read: %v %v", hits, err)
	}
	before := layoutInventory(t, out)
	layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site)
	layoutSuccess(t, "publish", "--state", private, "--out", out)
	if !reflect.DeepEqual(before, layoutInventory(t, out)) {
		t.Fatal("unchanged handoff rewrote output")
	}
}

func TestLayoutUpdateNoopAndComplete(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron"), "b.html": layoutHTML("Gull", "gull")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	before, public := layoutInventory(t, private), layoutInventory(t, out)
	result := layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	if result["unchanged"] != true {
		t.Fatal(result)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("no-op update changed files")
	}
	if err := os.Remove(filepath.Join(site, "b.html")); err != nil {
		t.Fatal(err)
	}
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	engine, err := layoutsearch.Open(context.Background(), layoutTestFetcher(out))
	if err != nil {
		t.Fatal(err)
	}
	hits, err := engine.Search(context.Background(), "gull", "en")
	if err != nil || len(hits) != 0 {
		t.Fatalf("complete removal: %v %v", hits, err)
	}
}

func TestLayoutDryUpdate(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Gull", "gull")})
	before, public := layoutInventory(t, private), layoutInventory(t, out)
	result := layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--dry-run")
	if result["dry_run"] != true || result["receipt"] != nil {
		t.Fatal(result)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("dry update changed files")
	}
}

func TestLayoutSavedCandidateConflict(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
	layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site)
	store, err := layoutstate.Open(private, out)
	if err != nil {
		t.Fatal(err)
	}
	extraction, err := analysis.ExtractHTML("b", []byte(layoutHTML("Gull", "gull")))
	if err != nil {
		t.Fatal(err)
	}
	_, err = layoutbuild.Prepare(context.Background(), store, layoutbuild.ChangeSet{Changes: []layoutbuild.Change{{Upsert: &layoutbuild.Document{SourceKey: "b", URL: "/b", Extraction: extraction}}}}, layoutbuild.Options{Lineage: "different"})
	if err != nil {
		t.Fatal(err)
	}
	before := layoutInventory(t, private)
	_, code := cli(t, "publish", "--state", private, "--out", out)
	if code != "conflict" {
		t.Fatalf("stale plan: %s", code)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || len(layoutInventory(t, out)) != 0 {
		t.Fatal("conflicting publication mutated state or created a host")
	}
}

func TestLayoutConsumers(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "the blue heron lands"), "b.html": layoutHTML("Gull", "the gull lands")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	initial, err := layoutsearch.Verify(context.Background(), layoutTestFetcher(out))
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "the changed heron lands")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "the blue heron lands")})
	third := layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	if third["revision"] != float64(3) {
		t.Fatal("fixture must publish three generations", third)
	}
	closure, err := layoutsearch.Verify(context.Background(), layoutTestFetcher(out))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, path := range closure {
		known[path] = true
	}
	reused := 0
	for _, path := range initial {
		if strings.HasPrefix(path, "objects/") && known[path] {
			reused++
		}
	}
	if reused == 0 {
		t.Fatal("fixture did not reuse immutable objects")
	}
	layoutSuccess(t, "check", "--out", out)
	before, public := layoutInventory(t, private), layoutInventory(t, out)
	layoutSuccess(t, "check", "--deep", "--state", private, "--out", out, "--site", site)
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("deep check changed source directories")
	}
	result := layoutSuccess(t, "search", "--out", out, "--trace", "heron")
	if result["total"] != float64(1) {
		t.Fatal(result)
	}
	fetched, ok := result["fetched"].([]any)
	if !ok || len(fetched) < 3 {
		t.Fatal("missing trace", result)
	}
	for _, row := range fetched {
		record := row.(map[string]any)
		path := record["path"].(string)
		if !known[path] || record["stored_bytes"].(float64) <= 0 {
			t.Fatal("trace outside verified closure", record)
		}
		data, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(path)))
		if err != nil || float64(len(data)) != record["stored_bytes"] {
			t.Fatalf("inexact trace bytes: %v %v", record, err)
		}
	}
	page := layoutSuccess(t, "search", "--out", out, "--limit", "1", "lands")
	if page["total"] != float64(2) || len(page["results"].([]any)) != 1 {
		t.Fatal("total must precede page selection", page)
	}
	rows := result["results"].([]any)
	if rows[0].(map[string]any)["url"] != "/a.html" {
		t.Fatal(rows)
	}
	if err := os.WriteFile(filepath.Join(out, "unreachable"), []byte("not exported"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(filepath.Dir(site), "export")
	exported := layoutSuccess(t, "export", "--out", out, "--dest", dest)
	files := layoutInventory(t, dest)
	for _, path := range exported["paths"].([]any) {
		if files[path.(string)] == "" {
			t.Fatal("missing exported path", path)
		}
	}
	if len(files) != len(exported["paths"].([]any)) || files["unreachable"] != "" {
		t.Fatal("not the exact closure")
	}
	layoutSuccess(t, "check", "--out", dest)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Changed", "not the original source")})
	_, code := cli(t, "check", "--deep", "--state", private, "--out", out, "--site", site)
	if code == "" {
		t.Fatalf("changed source should fail deep audit: %s", code)
	}
}
