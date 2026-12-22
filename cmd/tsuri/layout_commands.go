package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

func resolveCLIDirs(dirs map[string]string) (map[string]string, error) {
	var names []string
	for name, value := range dirs {
		if value != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var named [][2]string
	for _, name := range names {
		named = append(named, [2]string{name, dirs[name]})
	}
	roots, err := disjoint(named...)
	if err != nil {
		return nil, err
	}
	for i, name := range names {
		dirs[name] = roots[i]
	}
	return dirs, nil
}

func cliClientBundle() (*build.ClientBundle, error) {
	files, err := client.Files()
	if err != nil {
		return nil, err
	}
	provenance, err := client.ReadProvenance()
	if err != nil {
		return nil, err
	}
	bundle := &build.ClientBundle{Entry: "client/" + provenance.BuildID + "/tsuri.js"}
	for _, file := range files {
		bundle.Files = append(bundle.Files, index.AssetFile{Path: "client/" + provenance.BuildID + "/" + file.Name, Bytes: file.Data})
	}
	return bundle, nil
}

func cliPreparation(ctx context.Context, name string, args []string) (*state.Store, *build.Plan, func() error, error) {
	f := newFlags(name)
	private, indexDir := f.str("state", "", true), f.str("index-dir", "", true)
	site, records := f.str("site", "", false), f.str("records", "", false)
	lineage, metadata := f.str("lineage", "tsuri", false), f.str("metadata", "", false)
	complete := f.boolean("complete")
	dry := new(bool)
	if name == "update" {
		dry = f.boolean("dry-run")
	}
	if _, err := f.parse(args, 0, 0); err != nil {
		return nil, nil, nil, err
	}
	if (site.v == "") == (records.v == "") {
		return nil, nil, nil, fail(codeUsage, "%s requires exactly one of --site or --records", name)
	}
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "index-dir": indexDir.v, "site": site.v})
	if err != nil {
		return nil, nil, nil, err
	}
	store, err := state.Open(dirs["state"], dirs["index-dir"])
	if err != nil {
		return nil, nil, nil, err
	}
	var recordsPath string
	if records.v != "" {
		recordsPath, err = resolve(records.v)
		if err != nil {
			return nil, nil, nil, err
		}
		if within(dirs["state"], recordsPath) || within(dirs["index-dir"], recordsPath) {
			return nil, nil, nil, fail(codeUnsafePath, "records file is inside state or index-dir")
		}
	}
	parent, err := store.Root(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	config := state.Config{FormatMinor: format.Minor}
	if parent != nil {
		config = parent.Pointer.Config
		if !lineage.set {
			lineage.v = parent.Pointer.Lineage
		}
	}
	if metadata.set {
		config.Metadata = nil
		if metadata.v != "" {
			seen := map[string]bool{}
			for _, field := range strings.Split(metadata.v, ",") {
				if field == "" || field != strings.TrimSpace(field) || seen[field] {
					return nil, nil, nil, fail(codeUsage, "metadata names must be distinct and non-empty")
				}
				seen[field] = true
				config.Metadata = append(config.Metadata, field)
			}
			sort.Strings(config.Metadata)
		}
	}
	if err := config.Validate(); err != nil {
		return nil, nil, nil, fail(codeUsage, "metadata configuration: %v", err)
	}
	bundle, err := cliClientBundle()
	if err != nil {
		return nil, nil, nil, err
	}
	scratch, err := newCLIScratch(dirs["state"], dirs["index-dir"], dirs["site"])
	if err != nil {
		return nil, nil, nil, err
	}
	cleanup := func() error { return os.RemoveAll(scratch) }
	options := build.Options{
		IndexDir:   store.IndexDir(),
		Lineage:    lineage.v,
		Config:     config,
		Client:     bundle,
		DryRun:     *dry,
		ScratchDir: scratch,
	}

	var next func() (build.Change, bool, error)
	var stop func()
	if site.v != "" {
		next, stop = streamPull(ctx, func(c context.Context, emit func(build.Change) error) error {
			return walkSite(c, dirs["site"], emit)
		})
	} else {
		next, stop = streamPull(ctx, func(c context.Context, emit func(build.Change) error) error {
			return walkRecords(c, recordsPath, emit)
		})
	}
	defer stop()

	plan, err := build.PrepareStream(ctx, store, *complete, next, options)
	if err != nil {
		return nil, nil, nil, errors.Join(err, cleanup())
	}
	return store, plan, cleanup, nil
}

func planResult(p *build.Plan) map[string]any {
	var written uint64
	for _, n := range p.Counters.ObjectsWritten {
		written += n
	}
	return map[string]any{
		"lineage":   p.Pointer.Lineage,
		"revision":  p.Pointer.Revision,
		"manifest":  p.Pointer.Manifest.Path(),
		"uploads":   int(written) + len(p.ClientFiles),
		"counters":  p.Counters,
		"unchanged": p.Unchanged,
	}
}

func runPrepare(ctx context.Context, args []string, stdout io.Writer) (err error) {
	_, plan, cleanup, err := cliPreparation(ctx, "prepare", args)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	return emit(stdout, planResult(plan))
}

func runUpdate(ctx context.Context, args []string, stdout io.Writer) (err error) {
	store, plan, cleanup, err := cliPreparation(ctx, "update", args)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	result := planResult(plan)
	result["receipt"] = nil
	if plan.DryRun {
		result["dry_run"] = true
		result["report"] = map[string]any{"checked": true, "verified": false}
		return emit(stdout, result)
	}
	if plan.Unchanged {
		return emit(stdout, result)
	}
	receipt, err := publish.Publish(ctx, store, plan, publish.Options{})
	if err != nil {
		return err
	}
	result["receipt"] = receipt
	result["report"] = map[string]any{"verified": receipt != nil}
	return emit(stdout, result)
}

func runPublish(ctx context.Context, args []string, stdout io.Writer) error {
	f := newFlags("publish")
	private, indexDir := f.str("state", "", true), f.str("index-dir", "", true)
	dry := f.boolean("dry-run")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "index-dir": indexDir.v})
	if err != nil {
		return err
	}
	store, err := state.Open(dirs["state"], dirs["index-dir"])
	if err != nil {
		return err
	}
	plan, raw, err := build.LoadSavedPlan(ctx, store)
	if err != nil {
		return err
	}
	if raw == nil {
		return fail(codeNothingStaged, "no preparation handoff")
	}
	result := planResult(plan)
	result["receipt"] = nil
	if *dry {
		result["dry_run"] = true
		result["report"] = map[string]any{"checked": true, "verified": false}
		return emit(stdout, result)
	}
	receipt, err := publish.Publish(ctx, store, plan, publish.Options{})
	if err != nil {
		return err
	}
	result["receipt"] = receipt
	result["report"] = map[string]any{"verified": receipt != nil}
	return emit(stdout, result)
}
