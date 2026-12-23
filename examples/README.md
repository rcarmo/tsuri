# Examples

- `site/` holds MIT-licensed bilingual (`en` + `pt`) HTML pages for CLI testing (`tsuri update --state ./.tsuri-state --index-dir ./public-search --site examples/site --complete`).
- `embed/` holds a runnable Go program that indexes JSON records into `--state` and `--index-dir` with `state.Open`, `build.Prepare`, `publish.Publish` and `search.Run`.
