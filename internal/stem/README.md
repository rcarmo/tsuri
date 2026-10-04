# Generated Snowball stemmers

`english` and `portuguese` are generated Go code. `snowball` is the Snowball Go runtime. Ordinary builds need only Go; regeneration needs the Snowball compiler, which is written in C.

| Item | Value |
|---|---|
| Source | [snowball v3.0.0](https://github.com/snowballstem/snowball/tree/v3.0.0), archive SHA-256 `4100b983cec95e1e6c998ea57b220d235f082b9ef6e837afb97dee0bb0a65d14` |
| `algorithms/english.sbl` | SHA-256 `442c915507eb23acab6809edad5860aa6309e3144acdfb2bf7513b2a94fa0180` |
| `algorithms/portuguese.sbl` | SHA-256 `e74ad94b1d5b82a8edffb753d6c1e514dddd0ae4515eec1dc1ab12c20096136e` |
| `go/among.go` | SHA-256 `c9a99a78b0e09856505418aacd0452ee90ad1368678410496de13753b68ad91d`, copied unchanged |
| `go/env.go` | SHA-256 `137f7a166697b92b5b051ca0202562022174a5ab099cd943275f96822fcf3140`, copied unchanged |
| `go/util.go` | SHA-256 `bae471cc6f780b4ed9337dc900357f063264d65e83aec3ff2679352a4c3dfae0`, copied unchanged |
| Licence | BSD 3-clause, [COPYING.snowball](COPYING.snowball) |

Regenerate from an unpacked Snowball v3.0.0 tree after building its `snowball` compiler:

```sh
make stemmers SNOWBALL_SRC=/path/to/snowball-3.0.0
```

Do not edit the generated files by hand. `analysis.TestSnowballConformance` checks them against samples of the Snowball reference data in [testdata/snowball](../../testdata/snowball).
