// Command embed is a generic Go consumer of the Tsuri library (SC-020,
// TSURI-001.12). It reads application records, prepares an incremental
// generation in memory, publishes it to a local directory and promotes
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
	"flag"
	"fmt"
	"html"
	"os"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
)

// Record is the application's own document model. Here it carries a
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

func run(ctx context.Context, stateDir, out, records, language string, dryRun bool) error {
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
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: r.Key, URL: r.URL, Title: r.Title, Extraction: ex}})
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	store := state.DirStore{Dir: stateDir}
	staged := build.MemorySink{}
	plan, err := build.PrepareStore(ctx, store, "embed-example", state.Options{}, changes, staged)
	if err != nil {
		return err
	}
	result := map[string]any{"counters": plan.Counters, "unchanged": plan.Unchanged, "promoted": false}
	if !plan.Unchanged {
		receipt, _, err := publish.Publish(ctx, store, &publish.LocalHost{Dir: out}, plan, staged, publish.Options{DryRun: dryRun})
		if err != nil {
			return err
		}
		result["receipt"] = receipt
		// The receipt decides promotion: only a verified publication that
		// really happened advances the private checkpoint.
		if receipt.Verified && !receipt.DryRun {
			if err := store.Commit(receipt); err != nil {
				return err
			}
			result["promoted"] = true
		}
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
