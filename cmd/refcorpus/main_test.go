package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandsAndStrictFlags(t *testing.T) {
	for _, args := range [][]string{nil, {"bad"}, {"digest", "extra"}, {"digest", "--out", "ignored"}, {"records", "--work", "ignored"}, {"digest", "--pages", "-1"}, {"site"}, {"measure"}} {
		if err := run(context.Background(), args, new(bytes.Buffer), new(bytes.Buffer)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"digest", "--pages", "0"}, &out, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := run(context.Background(), []string{"records", "--pages", "2"}, &out, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	for range 2 {
		var r map[string]any
		if err := dec.Decode(&r); err != nil || r["upsert"] == nil {
			t.Fatalf("missing record %v", err)
		}
	}
	path := filepath.Join(t.TempDir(), "records.jsonl")
	if err := run(context.Background(), []string{"records", "--pages", "2", "--out", path}, new(bytes.Buffer), new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"records", "--pages", "2", "--out", path}, new(bytes.Buffer), new(bytes.Buffer)); err == nil {
		t.Fatal("overwrote records")
	}
}
func TestMeasurementPathScope(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TSURI_TMP_ROOT", root)
	goodWork := filepath.Join(root, "runs", "work")
	goodReport := filepath.Join(root, "runs", "report.json")
	for _, pair := range [][2]string{{filepath.Dir(root), goodReport}, {goodWork, filepath.Join(filepath.Dir(root), "escape.json")}, {goodWork, filepath.Join(goodWork, "report.json")}, {goodWork, filepath.Join(root, "binary")}} {
		err := run(context.Background(), []string{"measure", "--pages", "1", "--tsuri", "missing-binary", "--work", pair[0], "--report", pair[1]}, new(bytes.Buffer), new(bytes.Buffer))
		if err == nil {
			t.Fatal("accepted unsafe paths")
		}
		if _, err := os.Stat(goodWork); err == nil {
			t.Fatal("created work before validating paths")
		}
	}
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err == nil {
		if err := validateScopedPath(root, filepath.Join(link, "report.json")); err == nil {
			t.Fatal("accepted symlink escape")
		}
	}
}
