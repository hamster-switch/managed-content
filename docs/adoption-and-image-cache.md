# Candidate adoption and image cache

## State separation

`contentapi.Store` persists three independent layers:

1. a verified remote candidate snapshot;
2. the currently adopted common snapshot and its rollback history;
3. site tutorial-step and complete-template overrides.

`contentapi.ReleaseClient` queries GitHub Releases rather than the repository
default branch, filters out drafts/prereleases/non-`content-v` tags, verifies the
manifest before downloading declared assets, enforces per-response and snapshot
size limits, then validates every asset hash and content schema. An invalid
newest formal Release is a hard failure; the client does not silently downgrade
to an older snapshot.

Staging, previewing and rejecting a candidate never changes the adopted pointer.
Adoption and rollback require the exact version string supplied by the admin
confirmation UI. Rollback only changes the adopted common pointer; override
files remain byte-for-byte unchanged.

Tutorial previews classify stable step IDs as added, modified or deleted and
flag an override conflict when a changed/deleted remote step has a site layer.
Template bodies are never auto-merged. A changed common template body or its
metadata flags the stable template ID when a site template override exists.
Read-only APIs return candidate and adopted bodies by stable asset ID and list
the available adopted history, allowing gateway UIs to render candidate/current/
rollback comparisons without reading store paths directly.

## Images

`imagecache.Cache` supports common Release/site images and HTTPS external image
refreshes. External requests:

- reject userinfo, fragments, non-HTTPS URLs, localhost, private, link-local,
  carrier-grade NAT, documentation, benchmark, multicast and reserved ranges;
- resolve and validate every address before the request and again in the actual
  dial path, so DNS rebinding cannot switch the connection to a blocked IP;
- repeat validation on every redirect and stop after five redirects;
- bypass environment HTTP proxies so the validated target is the connected
  target;
- limit request time, bytes, MIME and decoded pixel dimensions;
- cache only PNG, JPEG and GIF under a SHA-256 filename.

The returned entry exposes only a local cache name, never the external URL. A
manual refresh failure returns the previous valid entry with a warning. Garbage
collection removes only hash-named files absent from the caller-provided live
reference set.
