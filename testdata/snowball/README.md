# Snowball stemmer samples

Each line is `<word> <expected stem>`. The files contain every 40th line, starting at line 1, of `voc.txt` paired with `output.txt` from [snowball-data](https://github.com/snowballstem/snowball-data) commit `a0ec0d0a2839ec885878868de20fcb63209d92b0`:

| File | Source | Lines |
|---|---|---|
| `english.sample.txt` | `english/voc.txt`, `english/output.txt` | 1067 |
| `portuguese.sample.txt` | `portuguese/voc.txt`, `portuguese/output.txt` | 801 |

The expected stems come from the Snowball project, not from Tsuri. `analysis.TestSnowballConformance` compares the generated stemmers in `internal/stem` with them. snowball-data is distributed under the BSD 3-clause licence in [COPYING](COPYING).
