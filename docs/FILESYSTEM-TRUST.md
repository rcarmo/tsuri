# Filesystem trust boundaries

Tsuri's local filesystem helpers run with the embedding process's permissions. Use private state and staging directories owned by that process, outside every served directory. Treat directory ownership separately from validation of index bytes.

| API | Path and link behaviour | Caller obligation |
|---|---|---|
| `publish.LocalHost` | Validates relative paths and uses `os.Root` for public file operations. A link that escapes the opened root is rejected. Head changes use the host's conditional swap and lock. | Select a trusted root directory. Keep private state disjoint from public output. Use `Publish` or `PublishRecords` for publication, not direct head writes. |
| `search.DirFetcher` | Checks `fs.ValidPath`, then opens the joined path with `os.Open`. Symbolic links can lead outside the directory. Content digests and decoding limits are checked by the search engine after reading. | Supply a trusted local directory tree. For remote/untrusted hosting use the HTTP fetcher or a caller-owned confined Fetcher. Digest validation does not confine filesystem reads. |
| `build.DirSink` | Joins the supplied path and writes with ordinary filesystem calls. It does not validate arbitrary caller-supplied paths or confine symbolic links. | Use only generator-produced paths in a private, trusted staging directory. Do not pass untrusted plans or arbitrary names directly to `Put` or `Get`. `publish.CheckPlan` validates each upload path before reading its staged bytes. |
| `index.Output.Write` | Writes the caller-owned `Output.Files` map using joined paths and ordinary filesystem calls; switches head last. It has no parent precondition or publisher journal. | Use only locally generated, unmodified outputs with a single writer and a trusted destination tree. Do not deserialize an untrusted map into Output and call Write. Use the publisher for conditional, recoverable publication. |
| CLI site scan | Rejects symbolic links and non-regular files; checks that each opened page is the file inspected by the scan. | Prevent adversarial concurrent changes to parent directories. Declare `--complete` only for a successful complete source snapshot. |
| `web.Handler` | Rejects hidden components, links at any path component and non-regular files; checks final opened-file identity. | Keep the served root trusted. Concurrent replacement of directory components is outside the preview server's threat model. |

The direct staging and indexing helpers are trusted in-process APIs, not sandboxes for arbitrary paths. They do not receive untrusted upload paths in the normal CLI workflow: generators construct staged paths, while the publisher validates plan paths before using an ObjectSource. Changing these helpers into separate confinement boundaries would require an API and concurrency contract beyond lexical path rejection.

Do not serve private state, staged candidates, journals, receipts, GC plans or credentials. Run untrusted adapters in a separate least-privilege process if they must supply filesystem paths. A caller-owned confined Fetcher should hold a directory handle for the operation and enforce its symlink policy when opening each file; checking a path and later opening it is insufficient against concurrent directory replacement.

This assessment resolves audit issue #9 by specifying the supported trust boundary. No remote exploit was reproduced and no ranking, search or publication semantics were changed.
