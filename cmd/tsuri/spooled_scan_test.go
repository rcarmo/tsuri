package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
)

func TestSpooledSiteScan(t *testing.T) {
	ctx := context.Background()
	root, scratch := t.TempDir(), t.TempDir()
	for name, data := range map[string]string{
		"b.html":             "<html lang='pt'><title>B</title><body>garça</body></html>",
		"sub/index.htm":      "<html lang='en'><body><h1>Heron</h1>marsh</body></html>",
		".hidden/index.html": "<body>hidden</body>",
		"other.txt":          "ignored",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	baseline, _, err := scanSite(root)
	if err != nil {
		t.Fatal(err)
	}
	want, err := build.Normalise(build.ChangeSet{Changes: baseline, Complete: true})
	if err != nil {
		t.Fatal(err)
	}
	spool, err := build.NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if err := scanSiteSpool(ctx, root, spool); err != nil {
		t.Fatal(err)
	}
	var got []build.Change
	if err := spool.Walk(ctx, func(change build.Change) error { got = append(got, change); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got, want.Changes) {
		t.Fatalf("scan differs: %#v %#v", got, want.Changes)
	}
}

func TestSpooledSiteScanFailure(t *testing.T) {
	root, scratch := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.html"), []byte("<body>valid</body>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.html", filepath.Join(root, "z.html")); err != nil {
		t.Fatal(err)
	}
	spool, err := build.NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	if err := scanSiteSpool(context.Background(), root, spool); err == nil {
		t.Fatal("accepted unsafe partial scan")
	}
	if err := spool.Walk(context.Background(), func(build.Change) error { t.Fatal("exposed partial scan"); return nil }); err == nil {
		t.Fatal("partial spool was sealed")
	}
	if err := os.Remove(filepath.Join(root, "z.html")); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	second, err := build.NewChangeSpool(scratch, true)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := scanSiteSpool(cancelled, root, second); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan: %v", err)
	}
	if err := second.Walk(context.Background(), func(build.Change) error { return nil }); err == nil {
		t.Fatal("cancelled scan sealed spool")
	}
}
