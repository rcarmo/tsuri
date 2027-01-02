# Build and publish the architecture book

Install the Bun version in `BUN_VERSION`, then run these commands from the repository root:

```sh
bun install --frozen-lockfile --ignore-scripts
bun x playwright install --only-shell chromium
bun run build
bun run test:book
```

On Linux, add `--with-deps` to the browser install if the system libraries are missing. Set `PLAYWRIGHT_BROWSERS_PATH` on both the install and build commands to use a shared browser cache. The build requires the Chromium revision selected by the locked Playwright package and does not use a system browser. Install Poppler (`pdftotext`) to run the searchable-text check that CI requires.

The site is written to `book/site/`. Serve that directory with a static HTTP server. `bun run build:book` writes only `book/site/book/tsuri.pdf`. Set `BOOK_PUBLISHED_AT` to an ISO 8601 timestamp to reproduce the publication label; CI uses the last commit that changed the book inputs. The tests compare the copies in `book/sources/` with their Git revision, so run them from a checkout with that history.

## GitHub Pages

In **Settings → Pages**, set **Source** to **GitHub Actions**. Set the `github-pages` environment to allow deployment from `master` only. If Pages is disabled, an administrator can enable it after merging the workflow:

```sh
gh api --method POST repos/rcarmo/tsuri/pages -f build_type=workflow
```

If the site exists with a different source, use `--method PUT` instead. Run **Architecture book** on `master` after configuring Pages. The workflow deploys a Pages artifact and mirrors the same files to `gh-pages`. The branch is a mirror; it does not trigger the hosted deployment. Do not select **Deploy from a branch**.

Pull requests only build and validate. A deployment checks the latest book inputs on `master` after it obtains the publication lock. An unrelated push does not invalidate a completed build. If only deployment failed, rerun the failed job to reuse its artifact; rerun all jobs if that artifact has expired.
