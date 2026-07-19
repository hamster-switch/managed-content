# Hamster Switch Managed Content

Signed, versioned **candidate snapshots** for Hamster Switch gateway tutorials,
complete YAML templates and common image assets.

This repository never authorizes code execution and never overwrites a site's
current tutorial, template or override layer. Gateways download formal Releases,
verify the repository-specific Ed25519 signature and every SHA-256 digest, then
show a diff for an administrator to accept or reject.

## Maintainer workflow

```bash
go run ./cmd/managed-content validate --source content --ack-warning SECRET_OUTPUT
go run ./cmd/managed-content build --source content --output dist --version 0.1.0 --ack-warning SECRET_OUTPUT
go run ./cmd/managed-content diff --current old/manifest.json --candidate dist/manifest.json
```

Tutorial prose is intentionally not included in the initial snapshot. Add it
later under `content/tutorials/` following
[`content/tutorials/README.md`](content/tutorials/README.md). The complete YAML
template is editable as ordinary text under `content/templates/`; publishing a
new common version does not mutate an administrator's site copy.

Gateway implementations can reuse `contentapi.Store` for verified candidates,
three-way previews, explicit adoption/rejection, site overrides and rollback.
The `imagecache` package provides HTTPS-only image upload/fetch/cache handling,
per-connection DNS/IP checks, redirect checks and byte/MIME/pixel limits. See
[`docs/adoption-and-image-cache.md`](docs/adoption-and-image-cache.md).

## Trust root

The private signing seed is stored only in the repository Actions secret
`HAMSTER_CONTENT_ED25519_PRIVATE_KEY`. The distinct public key and exact byte
contract are documented in [`docs/release-contract.md`](docs/release-contract.md).
