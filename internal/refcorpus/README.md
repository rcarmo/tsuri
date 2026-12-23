# internal/refcorpus

Deterministic SplitMix64 benchmark corpus generator and isolated cgroup runner (`cmd/refcorpus`), producing `~2,000`-word pages (`70%` `en`, `30%` `pt`) with Zipfian vocabulary, headings, searchable metadata (`description`, `summary`), filters (`section`, `year`, `tag`) and sorts (`date`, `title`).

Profiles: `r1k` (`1,000` pages), `r5k` (`5,000` pages), `r10k` (`10,000` pages, `19.88M` words, `173.0 MB` HTML — ratified production benchmark) and `r20k` (`20,000` pages stress profile).

```sh
make bench-build BENCH_PROFILE=r10k
```

See [../../docs/decisions/resource-budgets.md](../../docs/decisions/resource-budgets.md) for ratified ceilings and measured figures.
