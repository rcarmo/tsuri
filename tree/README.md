# tree

Package `tree` implements deterministic content-defined chunked B-trees (`tsuri-cdc-3`) across all six Format Major 3 roles (`RoleTerms`, `RolePostings`, `RoleFilters`, `RoleMembers`, `RoleSorts`, `RolePages`).

- `Cuts` hashes canonical item keys once (`SHA-256("tsuri-cdc-3" || role || level || key)`) against role-specific chunk targets (`20 KiB` `TermLeaf`, `4 KiB` `PageLeaf`, `16 KiB` `Node`, `64 KiB` overflow/filter/sort chunks).
- `BuildStream` and `BuildSplicedStream` encode leaves across bounded workers without retaining completed subtrees; when a `ReusePolicy` is supplied, clean parent leaves overlapping zero dirty keys are spliced directly by descriptor without reading or re-compressing their bytes.
- `Walk`, `Lookup`, `CheckRoot`, `CheckChild` and `VerifyCanonical` validate key order, bounds, counts and canonical cut boundaries on untrusted reads.
