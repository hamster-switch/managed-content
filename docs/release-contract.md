# Release contract

Consumers read only formal, non-draft, non-prerelease Releases tagged
`content-vMAJOR.MINOR.PATCH`. They never read candidate data from the default
branch.

Each Release contains `manifest.json`, `manifest.json.sig` and every asset in
the signed manifest. The signature covers the exact UTF-8 manifest bytes,
including the final LF. Each asset declares its immutable GitHub Release name;
asset SHA-256 values are lowercase hexadecimal.

Repository-specific Ed25519 public key:

```text
7Hd2E2OF8wLrBrrYJXwBHCE+Y0SfgjzOAZI9VCZ2r2c=
```

The private seed exists only in the Actions secret
`HAMSTER_CONTENT_ED25519_PRIVATE_KEY`. It is different from the
`server-integrations` code-signing key. A key rotation requires a reviewed
consumer update; a content Release cannot rotate its own trust root.

## Adoption boundary

Verification creates a remote candidate only. A gateway maintains three
separate states: last downloaded candidate, currently adopted common snapshot,
and site overrides. Tutorial steps are compared by stable ID. Complete YAML
templates are compared as whole files and are never auto-merged or silently
adopted. Rejecting or rolling back a common snapshot leaves site overrides
unchanged.

`SECRET_OUTPUT` is a publish warning because the final client YAML needs the
subscription-specific credential. It requires an explicit acknowledgement.
Unknown variables, malformed DSL, schema errors and signature/hash failures are
hard errors and have no bypass flag.

DSL v1 renderers must serialize every placeholder value as a JSON-compatible
YAML scalar/array/object; template text never receives a raw unescaped value.
The `providers` block may repeat only over the normalized provider list. This
keeps the context closed and prevents credentials from becoming template code.

Go gateway integrations may import `github.com/hamster-switch/managed-content/contentapi`
to reuse the embedded trust root, manifest decoder and asset hash verifier.
