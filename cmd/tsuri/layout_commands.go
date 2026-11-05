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
	private, out := f.str("state", "", true), f.str("out", "", true)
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
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "out": out.v, "site": site.v})
	if err != nil {
		return nil, nil, nil, err
	}
	store, err := state.Open(dirs["state"], dirs["out"])
	if err != nil {
		return nil, nil, nil, err
	}
	if records.v != "" {
		path, err := resolve(records.v)
		if err != nil {
			return nil, nil, nil, err
		}
		if within(dirs["state"], path) || within(dirs["out"], path) {
			return nil, nil, nil, fail(codeUnsafePath, "records file is inside state or output")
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
	options := build.Options{Lineage: lineage.v, Config: config, Client: bundle, DryRun: *dry}
	cleanup := func() error { return nil }
	spooled := site.v != "" && parent == nil
	if *dry || spooled {
		scratch, err := newCLIScratch(dirs["state"], dirs["out"], dirs["site"])
		if err != nil {
			return nil, nil, nil, err
		}
		options.ScratchDir = scratch
		cleanup = func() error { return os.RemoveAll(scratch) }
	}
	if spooled {
		spool, err := build.NewChangeSpool(options.ScratchDir, *complete)
		if err != nil {
			return nil, nil, nil, errors.Join(err, cleanup())
		}
		removeScratch := cleanup
		cleanup = func() error { return errors.Join(spool.Close(), removeScratch()) }
		if err := scanSiteSpool(ctx, dirs["site"], spool); err != nil {
			return nil, nil, nil, errors.Join(err, cleanup())
		}
		plan, err := build.PrepareSpooled(ctx, store, spool, options)
		if err != nil {
			return nil, nil, nil, errors.Join(err, cleanup())
		}
		return store, plan, cleanup, nil
	}
	var changes []build.Change
	if site.v != "" {
		changes, _, err = scanSite(dirs["site"])
	} else {
		changes, err = readRecords(records.v)
	}
	if err != nil {
		return nil, nil, nil, errors.Join(err, cleanup())
	}
	plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changes, Complete: *complete}, options)
	if err != nil {
		return nil, nil, nil, errors.Join(err, cleanup())
	}
	return store, plan, cleanup, nil
}

func planResult(p *build.Plan) map[string]any {
	return map[string]any{"lineage": p.Pointer.Lineage, "revision": p.Pointer.Revision, "manifest": p.Pointer.Manifest.Path(), "uploads": len(p.Public) + len(p.ClientFiles), "released": len(p.Released), "counters": p.Counters, "unchanged": p.Unchanged}
}

func runPrepare(ctx context.Context, args []string, stdout io.Writer) (err error) {
	store, plan, cleanup, err := cliPreparation(ctx, "prepare", args)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	if _, err := build.SavePlan(ctx, store, plan); err != nil {
		return err
	}
	return emit(stdout, planResult(plan))
}

func finishCLIPlan(ctx context.Context, store *state.Store, receipt *state.Receipt, raw []byte) error {
	return store.WithLock(ctx, func(tx *state.Locked) error {
		if receipt != nil {
			if err := tx.Commit(*receipt); err != nil {
				return err
			}
		}
		return tx.RemovePlanIf(raw)
	})
}

func publishCLIPlan(ctx context.Context, store *state.Store, plan *build.Plan, raw []byte) (*state.Receipt, error) {
	if plan.Unchanged {
		return nil, finishCLIPlan(ctx, store, nil, raw)
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return nil, err
	}
	defer host.Close()
	receipt, err := publish.Publish(ctx, store, host, plan, publish.Options{Verify: publish.VerifyCandidate})
	if err != nil {
		return nil, err
	}
	if receipt == nil || !receipt.Verified || receipt.DryRun {
		return nil, fail("invalid_plan", "publication returned no verified receipt")
	}
	if err := finishCLIPlan(ctx, store, receipt, raw); err != nil {
		return nil, err
	}
	return receipt, nil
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
		if err := publish.CheckPlan(ctx, store, plan); err != nil {
			return err
		}
		result["dry_run"] = true
		result["report"] = map[string]any{"checked": true, "verified": false}
		return emit(stdout, result)
	}
	if plan.Unchanged {
		return emit(stdout, result)
	}
	raw, err := build.SavePlan(ctx, store, plan)
	if err != nil {
		return err
	}
	receipt, err := publishCLIPlan(ctx, store, plan, raw)
	if err != nil {
		return err
	}
	result["receipt"] = receipt
	result["report"] = map[string]any{"verified": true}
	return emit(stdout, result)
}

func cliStoreFlags(name string, args []string, allowDry bool) (*state.Store, bool, error) {
	f := newFlags(name)
	private, out := f.str("state", "", true), f.str("out", "", true)
	var dry *bool
	if allowDry {
		dry = f.boolean("dry-run")
	}
	if _, err := f.parse(args, 0, 0); err != nil {
		return nil, false, err
	}
	dirs, err := resolveCLIDirs(map[string]string{"state": private.v, "out": out.v})
	if err != nil {
		return nil, false, err
	}
	store, err := state.Open(dirs["state"], dirs["out"])
	return store, dry != nil && *dry, err
}

func runPublish(ctx context.Context, args []string, stdout io.Writer) (err error) {
	store, dry, err := cliStoreFlags("publish", args, true)
	if err != nil {
		return err
	}
	raw, err := store.ReadPlan(ctx)
	if err != nil {
		return err
	}
	if raw == nil {
		return fail(codeNothingStaged, "no preparation handoff")
	}
	plan, err := build.DecodePlan(ctx, store, raw)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, plan.Close()) }()
	result := planResult(plan)
	result["receipt"] = nil
	if dry {
		if err := publish.CheckPlan(ctx, store, plan); err != nil {
			return err
		}
		result["dry_run"] = true
		result["report"] = map[string]any{"checked": true, "verified": false}
		return emit(stdout, result)
	}
	receipt, err := publishCLIPlan(ctx, store, plan, raw)
	if err != nil {
		return err
	}
	result["receipt"] = receipt
	result["report"] = map[string]any{"verified": receipt != nil && receipt.Verified}
	return emit(stdout, result)
}

func runRecover(ctx context.Context, args []string, stdout io.Writer) error {
	store, _, err := cliStoreFlags("recover", args, false)
	if err != nil {
		return err
	}
	raw, readErr := store.ReadPlan(ctx)
	if readErr != nil {
		raw = nil
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return err
	}
	defer host.Close()
	receipt, err := publish.Recover(ctx, store, host, publish.Options{Verify: publish.VerifyCandidate})
	if err != nil {
		return err
	}
	if receipt != nil {
		if err := finishCLIPlan(ctx, store, receipt, raw); err != nil {
			return err
		}
	}
	return emit(stdout, map[string]any{"receipt": receipt, "recovered": receipt != nil})
}

func runRollback(ctx context.Context, args []string, stdout io.Writer) error {
	store, _, err := cliStoreFlags("rollback", args, false)
	if err != nil {
		return err
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return err
	}
	defer host.Close()
	if err := publish.Rollback(ctx, store, host); err != nil {
		return err
	}
	return emit(stdout, map[string]any{"rolled_back": true})
}
