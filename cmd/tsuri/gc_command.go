package main

import (
	"context"
	"io"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func runGC(ctx context.Context, args []string, stdout io.Writer) error {
	f := newFlags("gc")
	private, indexDir := f.str("state", "", true), f.str("index-dir", "", true)
	keepStr := f.str("keep", "2", false)
	retain, apply := f.list("retain"), f.boolean("apply")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	keep, err := strconv.Atoi(keepStr.v)
	if err != nil || keep < 1 {
		return fail(codeUsage, "gc: --keep must be a positive integer")
	}
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "index-dir": indexDir.v})
	if err != nil {
		return err
	}
	store, err := state.Open(dirs["state"], dirs["index-dir"])
	if err != nil {
		return err
	}
	options := publish.GCOptions{KeepGenerations: keep, Apply: *apply}
	if len(*retain) > 0 {
		root, err := store.Root(ctx)
		if err != nil {
			return err
		}
		known := map[string]format.Digest{}
		if root != nil {
			known[root.Pointer.Manifest.Path()] = root.Pointer.Manifest.Digest
			for _, generation := range root.Pointer.Retained {
				known[generation.Manifest.Path()] = generation.Manifest.Digest
			}
		}
		for _, path := range *retain {
			digest, ok := known[path]
			if !ok {
				return fail(codeUsage, "gc: --retain %s names no retained generation", path)
			}
			options.Retain = append(options.Retain, digest)
		}
	}
	plan, err := publish.GC(ctx, store, options)
	if err != nil {
		return err
	}
	return emit(stdout, map[string]any{"plan": plan, "applied": *apply})
}
