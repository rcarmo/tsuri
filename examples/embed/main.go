// Command embed is a generic Go consumer of the Tsuri library (SC-020,
// TSURI-001.12). It reads application records, prepares an incremental
// generation in a private store, publishes it to a local directory and promotes
// the private checkpoint only for a verified, non-dry-run receipt.
//
// Applications replace the record source and the host: any type
// implementing publish.Host can carry the same head-last barriers and
// receipt contract to another static host.
//
//	go run ./examples/embed -state STATE -out OUT -records records.json [-dry-run]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"

	"gitea.local/rcarmo/tsuri/format"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

// Record is the application's own document model. It contains a
// rendered HTML fragment and an optional language; the bytes never touch
// the filesystem.
type Record struct {
	Key      string `json:"key"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	Language string `json:"language,omitempty"`
	HTML     string `json:"html"`
}

func main() {
	stateDir := flag.String("state", "", "private state directory")
	out := flag.String("out", "", "public output directory")
	records := flag.String("records", "", "JSON array of records")
	dryRun := flag.Bool("dry-run", false, "publish without writing or promoting")
	language := flag.String("language", "en", "language of records that declare none")
	flag.Parse()
	if *stateDir == "" || *out == "" || *records == "" || *language == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *stateDir, *out, *records, *language, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "embed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, stateDir, out, records, language string, dryRun bool) (err error) {
	b, err := os.ReadFile(records)
	if err != nil {
		return err
	}
	var recs []Record
	if err := json.Unmarshal(b, &recs); err != nil {
		return err
	}
	// Every record is offered as an upsert; Prepare skips records whose
	// fingerprint is unchanged without reanalysing them.
	var changes []build.Change
	for _, r := range recs {
		lang := r.Language
		if lang == "" {
			lang = language
		}
		// The fragment is wrapped in memory so extraction sees its language.
		doc := `<!doctype html><html lang="` + html.EscapeString(lang) + `"><body>` + r.HTML + `</body></html>`
		ex, err := analysis.ExtractHTML(r.Key, []byte(doc))
		if err != nil {
			return fmt.Errorf("%s: %w", r.Key, err)
		}
		changes = append(changes, build.Change{Upsert: &build.Document{SourceKey: r.Key, URL: r.URL, Title: r.Title, Extraction: ex}})
	}
	store, err := state.Open(stateDir, out)
	if err != nil {
		return err
	}
	options := build.Options{Lineage: "embed-example", Config: state.Config{FormatMinor: format.Minor}, DryRun: dryRun}
	if dryRun {
		scratch, err := exampleScratch(stateDir, out)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()
		options.ScratchDir = scratch
	}
	plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changes}, options)
	if err != nil {
		return err
	}
	result := map[string]any{"counters": plan.Counters, "unchanged": plan.Unchanged, "promoted": false}
	if dryRun {
		if err := publish.CheckPlan(ctx, store, plan); err != nil {
			return err
		}
	} else if !plan.Unchanged {
		host, err := publish.NewLocalHost(ctx, out, publish.LocalHostOptions{})
		if err != nil {
			return err
		}
		defer host.Close()
		receipt, err := publish.Publish(ctx, store, host, plan, publish.Options{Verify: publish.VerifyCandidate})
		if err != nil {
			return err
		}
		result["receipt"] = receipt
		// The receipt decides promotion: only a verified publication that
		// really happened advances the private checkpoint.
		if receipt != nil && receipt.Verified && !receipt.DryRun {
			if err := store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
				return err
			}
			result["promoted"] = true
		}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
