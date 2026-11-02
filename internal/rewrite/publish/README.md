# Publication plan envelopes

`checkEnvelope` binds a plan to the exact published pointer snapshot and
canonical parent/candidate heads, manifest models and stored bytes. It checks
revision, lineage, retained generations and complete configuration changes.
An unchanged plan has no writable object, release or client-file delta.

Every supplied object is decoded against its descriptor. Digests are unique
across public/private lists; private-role nodes are private writes. The
candidate manifest occurs once among public uploads. Releases are ordered,
unique and disjoint from additions. Newly declared client bytes match their
manifest declarations, while published paths keep their digest and size.
Validation reads source snapshots and immutable bytes without writing.

Envelope validity does not prove tree provenance, changed-row semantics or
interval membership. Those checks must independently derive the expected delta
from the change set and published parent before publication can start.

```sh
make test-focused TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
make test-focused CGO_ENABLED=1 GOFLAGS=-race TEST_PKGS=./internal/rewrite/publish TEST_RUN=.
```
