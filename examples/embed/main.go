// Command embed is a generic Go consumer of the Tsuri library (SC-020,
// TSURI-001.12). It reads application records, prepares a generation in a
// private store and publishes missing digests into a local --index-dir.
//
//	go run ./examples/embed -state STATE -index-dir INDEX_DIR -records records.json [-dry-run]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"os"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

type Record struct {
	Key      string `json:"key"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	Language string `json:"language,omitempty"`
	HTML     string `json:"html"`
}

func main() {
	stateDir := flag.String("state", "", "private state directory")
	indexDir := flag.String("index-dir", "", "local public index directory")
	records := flag.String("records", "", "JSON array of records")
	dryRun := flag.Bool("dry-run", false, "prepare without writing or promoting")
	language := flag.String("language", "en", "language of records that declare none")
	flag.Parse()
	if *stateDir == "" || *indexDir == "" || *records == "" || *language == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *stateDir, *indexDir, *records, *language, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "embed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, stateDir, indexDir, records, language string, dryRun bool) (err error) {
	b, err := os.ReadFile(records)
	if err != nil {
		return err
	}
	var recs []Record
	if err := json.Unmarshal(b, &recs); err != nil {
		return err
	}
	var changes []build.Change
	for _, r := range recs {
		lang := r.Language
		if lang == "" {
			lang = language
		}
		doc := `<!doctype html><html lang="` + html.EscapeString(lang) + `"><body>` + r.HTML + `</body></html>`
		ex, err := analysis.ExtractHTML(r.Key, []byte(doc))
		if err != nil {
			return fmt.Errorf("%s: %w", r.Key, err)
		}
		changes = append(changes, build.Change{Upsert: &build.Document{SourceKey: r.Key, URL: r.URL, Title: r.Title, Extraction: ex}})
	}
	store, err := state.Open(stateDir, indexDir)
	if err != nil {
		return err
	}
	options := build.Options{
		IndexDir: store.IndexDir(),
		Lineage:  "embed-example",
		Config:   state.Config{FormatMinor: format.Minor},
		DryRun:   dryRun,
	}
	if dryRun {
		scratch, err := exampleScratch(stateDir, indexDir)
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
	if !dryRun && !plan.Unchanged {
		receipt, err := publish.Publish(ctx, store, plan, publish.Options{})
		if err != nil {
			return err
		}
		result["receipt"] = receipt
		result["promoted"] = receipt != nil
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
