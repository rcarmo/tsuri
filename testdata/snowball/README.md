# Snowball stemmer samples

Each line is `<word> <expected stem>`, sampling every 40th line starting at line 1 of `voc.txt` paired with `output.txt` from [snowball-data](https://github.com/snowballstem/snowball-data) commits `a0ec0d0a2839ec885878868de20fcb63209d92b0` (en, pt) and `381b447563f9bef87b218ebbedde3159afdc3032` (v3.0.0 release vectors for de, es, fr, it, nl, sv, no, da, fi) across all 11 bundled Snowball stemmers (`english`, `portuguese`, `german`, `spanish`, `french`, `italian`, `dutch`, `swedish`, `norwegian`, `danish`, `finnish`).

`analysis.TestSnowballConformance` verifies `internal/stem/*` against these files. Distributed under the BSD-3-Clause licence in [COPYING](COPYING).
