# Wire schemas

No wire schema is frozen yet. Specify Tsuri's own versioned format, bootstrap, manifest, descriptors, plans and typed object envelopes before implementing codecs. The CBOR structures in [the spec](../docs/SPEC.md) are proposals.

Commit independent encoded/decoded goldens with provenance and expected validation failures. Cover bounds, malformed objects, decompression limits, determinism and future-version rejection. Never generate expectations solely with the encoder under test.
