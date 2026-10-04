# client/dist

Built browser client assets, committed so the CLI builds with Go alone. Do not edit them. Rebuild with `make client` (TinyGo); `PROVENANCE.json` records the TinyGo, Go and LLVM versions, the build command, a digest of the sources and each asset's SHA-256. `go test ./client` fails when the assets are stale or do not match their provenance.
