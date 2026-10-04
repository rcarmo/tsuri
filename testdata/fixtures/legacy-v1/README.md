# Retained v1 generation

`bundle.json` contains a synthetic v1 generation and its private build state, created by Tsuri at `d703bc2fb6c1321a647162fc9f793820652bdb3f`. It uses lineage `legacy`, source IDs 0 and 1, an English `heron` document at `/a`, and a Portuguese termless image document at `/b` with a `tag:photo` filter. No private site data is included. Licence: repository MIT.

The file map stores original bytes as base64 with a SHA-256 for each file. This is a compatibility fixture, not an independently produced format golden. Tests check that the retained reader verifies it, migration preserves IDs and unchanged fragments/postings, and the new generation restores the termless profile's filter.
