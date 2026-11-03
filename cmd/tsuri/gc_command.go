package main

import (
	"context"
	"io"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/publish"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func runGC(ctx context.Context, args []string, stdout io.Writer) error {
	f := newFlags("gc")
	private, out := f.str("state", "", true), f.str("out", "", true)
	retention, lifetime, grace := f.str("retention", "", true), f.str("lifetime", "", true), f.str("grace", "", true)
	retain, apply := f.list("retain"), f.boolean("apply")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "out": out.v})
	if err != nil {
		return err
	}
	store, err := state.Open(dirs["state"], dirs["out"])
	if err != nil {
		return err
	}
	options := publish.GCOptions{Now: time.Now().UTC()}
	for _, duration := range []struct {
		name, value string
		target      *time.Duration
	}{{"retention", retention.v, &options.Retention}, {"lifetime", lifetime.v, &options.SnapshotLifetime}, {"grace", grace.v, &options.CacheGrace}} {
		value, err := time.ParseDuration(duration.value)
		if err != nil {
			return fail(codeUsage, "gc: --%s: %v", duration.name, err)
		}
		*duration.target = value
	}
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
	plan, err := publish.PlanGC(ctx, store, options)
	if err != nil {
		return err
	}
	if *apply {
		host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
		if err != nil {
			return err
		}
		defer host.Close()
		if err := publish.CollectGarbage(ctx, store, host, plan); err != nil {
			return err
		}
	}
	return emit(stdout, map[string]any{"plan": plan, "applied": *apply})
}
