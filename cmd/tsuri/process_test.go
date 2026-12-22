package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutCommandProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "tsuri")
	command := exec.Command("go", "build", "-race=false", "-o", binary, "./cmd/tsuri")
	command.Dir = root
	// The CLI is a normal CGO-free executable even when its owning Go test is
	// race-instrumented. Command flags override inherited compiler GOFLAGS.
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -race"))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("ordinary CLI under parent race flags: %v\n%s", err, output)
	}
	run := func(args ...string) map[string]any {
		t.Helper()
		command := exec.Command(binary, args...)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		if err := command.Run(); err != nil {
			t.Fatalf("%v: %v %s", args, err, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("successful command wrote stderr: %s", stderr.String())
		}
		var result map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
	run("prepare", "--state", private, "--out", out, "--site", site)
	result := run("publish", "--state", private, "--out", out)
	receipt := result["receipt"].(map[string]any)
	if receipt["verified"] != true || receipt["dry_run"] != false {
		t.Fatal(result)
	}
	if result := run("search", "--out", out, "--trace", "heron"); result["total"] != float64(1) {
		t.Fatal(result)
	}
	invalid := exec.Command(binary, "prepare", "--unknown")
	var stdout, stderr bytes.Buffer
	invalid.Stdout, invalid.Stderr = &stdout, &stderr
	err = invalid.Run()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || stdout.Len() != 0 {
		t.Fatalf("usage process result: %v stdout=%q", err, stdout.String())
	}
	var failure struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(stderr.Bytes(), &failure); err != nil || failure.Error.Code != codeUsage || failure.Error.Message == "" {
		t.Fatalf("usage JSON: %v %s", err, stderr.String())
	}
}
