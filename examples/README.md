# Examples

- `site/`: minimal MIT-licensed bilingual (`en` + `pt`) HTML pages for testing the CLI (`tsuri update --state ./.tsuri-state --index-dir ./public-search --site examples/site --complete`).
- `embed/`: runnable Go program indexing JSON records into `--state` and `--index-dir` via `state.Open`, `build.Prepare`, `publish.Publish` and `search.Run`.
