# Generated Snowball stemmers

The 11 language packages under `internal/stem` are generated pure-Go code from Snowball v3.0.0; `snowball` is the Snowball Go runtime. Ordinary Go builds use the committed files directly without external tools.

| Item | SHA-256 / Value |
|---|---|
| Source | [snowball v3.0.0](https://github.com/snowballstem/snowball/tree/v3.0.0), archive `4100b983cec95e1e6c998ea57b220d235f082b9ef6e837afb97dee0bb0a65d14` |
| `algorithms/english.sbl` (`en`) | `442c915507eb23acab6809edad5860aa6309e3144acdfb2bf7513b2a94fa0180` |
| `algorithms/portuguese.sbl` (`pt`) | `e74ad94b1d5b82a8edffb753d6c1e514dddd0ae4515eec1dc1ab12c20096136e` |
| `algorithms/german.sbl` (`de`) | `3aec17ed7cb25017ed389dc1f4496a9faafc281b0f378eb8f4a2d393e3755b82` |
| `algorithms/spanish.sbl` (`es`) | `fef2179431b2356d4ce4ceaf31c9aafc42fa514d81bcfbcdb80cc79b98343f1e` |
| `algorithms/french.sbl` (`fr`) | `38d2dc7af5495c4b0f133cd58a9a2c847772b819ad41ecb33cc5bcae014e1509` |
| `algorithms/italian.sbl` (`it`) | `d4fd89d5095fdf18dd400e613ce7430be0a5ecdc13591c157798b66118b066f0` |
| `algorithms/dutch.sbl` (`nl`) | `0804bc66b3f6b60da03278565e7a7aa78d831d1fcc9153244cdbf2ce2d4c83d2` |
| `algorithms/swedish.sbl` (`sv`) | `5133858685743a0d62451f6a4ea37369e04f7d137159c4c933f7351ddede8bcc` |
| `algorithms/norwegian.sbl` (`no`/`nb`/`nn`) | `e90cfa4882436214ab9add742f0b30a5e14ebce9675051ae9a64917245e3dc2b` |
| `algorithms/danish.sbl` (`da`) | `864929d89395f2811461b91cb701672171bdf10e93f8bfb5bd4a6df19cb08991` |
| `algorithms/finnish.sbl` (`fi`) | `8f4365263ad0e658526d3dd82b50ecc1f9ff9ff1bff28dbd218325d314ad2066` |
| `go/among.go` | `c9a99a78b0e09856505418aacd0452ee90ad1368678410496de13753b68ad91d` |
| `go/env.go` | `137f7a166697b92b5b051ca0202562022174a5ab099cd943275f96822fcf3140` |
| `go/util.go` | `bae471cc6f780b4ed9337dc900357f063264d65e83aec3ff2679352a4c3dfae0` |
| Licence | BSD-3-Clause, [COPYING.snowball](COPYING.snowball) |

Regenerate from an unpacked Snowball v3.0.0 tree after compiling its `snowball` generator:

```sh
make stemmers SNOWBALL_SRC=/path/to/snowball-3.0.0
```

`analysis.TestSnowballConformance` verifies all 11 stemmers against [testdata/snowball](../../testdata/snowball).
