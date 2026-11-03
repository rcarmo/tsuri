package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/publish"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func TestLayoutRecoverAndRollback(t *testing.T) {
	for _, mode := range []string{"recover", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			site, private, out := layoutDirs(t)
			writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
			layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site)
			parentHead, err := os.ReadFile(filepath.Join(out, "head.json"))
			if err != nil {
				t.Fatal(err)
			}
			store, err := state.Open(private, out)
			if err != nil {
				t.Fatal(err)
			}
			parent, err := store.Root(ctx)
			if err != nil {
				t.Fatal(err)
			}
			writeFiles(t, site, map[string]string{"a.html": layoutHTML("Gull", "gull")})
			layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site)
			raw, err := store.ReadPlan(ctx)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := build.DecodePlan(ctx, store, raw)
			if err != nil {
				t.Fatal(err)
			}
			host, err := publish.NewLocalHost(ctx, out, publish.LocalHostOptions{})
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("visible smoke failure")
			receipt, publicationError := publish.Publish(ctx, store, host, plan, publish.Options{Verify: publish.VerifyCandidate, Smoke: func(context.Context, publish.Candidate) error { return injected }})
			if err := host.Close(); err != nil {
				t.Fatal(err)
			}
			if publicationError == nil || receipt != nil {
				t.Fatalf("visible failure returned receipt: %v %v", receipt, publicationError)
			}
			journal, err := store.Journal(ctx)
			if err != nil || journal == nil || journal.Phase != state.PhaseVisible {
				t.Fatalf("not visible: %v %v", journal, err)
			}
			unchanged, err := store.Root(ctx)
			if err != nil || unchanged.Digest != parent.Digest {
				t.Fatal("unverified candidate promoted")
			}
			result := layoutSuccess(t, mode, "--state", private, "--out", out)
			current, err := store.Root(ctx)
			if err != nil {
				t.Fatal(err)
			}
			head, err := os.ReadFile(filepath.Join(out, "head.json"))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "recover" {
				if result["recovered"] != true || current.Pointer.Revision != 2 || bytes.Equal(head, parentHead) {
					t.Fatalf("recovery did not verify and commit: %v", result)
				}
				if raw, err := store.ReadPlan(ctx); err != nil || raw != nil {
					t.Fatalf("recovered handoff remains: %v", err)
				}
			} else if result["rolled_back"] != true || current.Digest != parent.Digest || !bytes.Equal(head, parentHead) {
				t.Fatalf("rollback changed parent snapshot: %v", result)
			}
			journal, err = store.Journal(ctx)
			if err != nil || journal != nil {
				t.Fatalf("journal remains after %s: %v", mode, err)
			}
		})
	}
}

func TestLayoutGCPolicyAndPins(t *testing.T) {
	ctx := context.Background()
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site)
	store, err := state.Open(private, out)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Gull", "gull")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site)
	arguments := []string{"gc", "--state", private, "--out", out, "--retention", "48h", "--lifetime", "10m", "--grace", "1h", "--retain", parent.Pointer.Manifest.Path()}
	before, public := layoutInventory(t, private), layoutInventory(t, out)
	result := layoutSuccess(t, arguments...)
	if result["applied"] != false {
		t.Fatal(result)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("GC planning changed state")
	}
	layoutSuccess(t, append(arguments, "--apply")...)
	layoutSuccess(t, "check", "--out", out)
	invalid := append([]string(nil), arguments...)
	invalid[len(invalid)-1] = format.Descriptor{Kind: format.KindManifest, Digest: format.Digest("0000000000000000000000000000000000000000000000000000000000000000")}.Path()
	before, public = layoutInventory(t, private), layoutInventory(t, out)
	if _, code := cli(t, invalid...); code != codeUsage {
		t.Fatalf("unrecorded pin: %s", code)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("invalid pin mutated state")
	}
}

func TestLayoutUnreadableCompletePreservesSnapshots(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron"), "sub/b.html": layoutHTML("Gull", "gull")})
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site, "--complete")
	layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site, "--complete")
	unreadable := filepath.Join(site, "sub")
	if err := os.Chmod(unreadable, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(unreadable, 0700)
	if _, err := os.ReadDir(unreadable); err == nil {
		t.Skip("process can read permission-denied directories")
	}
	before, public := layoutInventory(t, private), layoutInventory(t, out)
	if _, code := cli(t, "prepare", "--state", private, "--out", out, "--site", site, "--complete"); code != codeIncompleteInput {
		t.Fatalf("incomplete scan: %s", code)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || !reflect.DeepEqual(public, layoutInventory(t, out)) {
		t.Fatal("failed complete scan changed state, head or handoff")
	}
	hits := layoutSuccess(t, "search", "--out", out, "gull")
	if hits["total"] != float64(1) {
		t.Fatal("unreadable subtree removed", hits)
	}
}

func TestLayoutEmptyHandoffAndPublicSymlinks(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{"a.html": layoutHTML("Heron", "heron")})
	layoutSuccess(t, "prepare", "--state", private, "--out", out, "--site", site)
	if err := os.WriteFile(filepath.Join(private, "plan.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	before := layoutInventory(t, private)
	if _, code := cli(t, "publish", "--state", private, "--out", out); code != "invalid_plan" {
		t.Fatalf("empty handoff: %s", code)
	}
	if !reflect.DeepEqual(before, layoutInventory(t, private)) || len(layoutInventory(t, out)) != 0 {
		t.Fatal("malformed handoff changed state")
	}
	layoutSuccess(t, "update", "--state", private, "--out", out, "--site", site)
	saved := filepath.Join(filepath.Dir(out), "head-copy")
	if err := os.Rename(filepath.Join(out, "head.json"), saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(saved, filepath.Join(out, "head.json")); err != nil {
		t.Fatal(err)
	}
	if _, code := cli(t, "check", "--out", out); code == "" {
		t.Fatal("verification followed a public symlink")
	}
	if _, err := fileFetcher(out).Fetch(context.Background(), "../head-copy", 4096); err == nil {
		t.Fatal("fetch escaped public root")
	}
}
