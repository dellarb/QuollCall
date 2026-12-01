# Implementation status

## Public repository and release automation

Status: in progress.

- Repository `dellarb/QuollCall` made public by the owner.
- Full-history secret scan (gitleaks v8.24.2, all refs, 17 commits): no leaks.
  Regex scan of tracked files: only test fixtures and canary strings.
- Release workflow `.github/workflows/release.yml`:
  - Runs gofmt, `go test -race`, and `go vet` before publishing.
  - Publishes multi-arch (AMD64 and ARM64) images to `ghcr.io/dellarb/quollcall`.
  - UAT builds run only on manual `workflow_dispatch`, pushing `:uat` and
    `:sha-<commit>`.
  - Releases run on `v*` tags, pushing `:<version>` and `:sha-<commit>`, then
    creating a GitHub Release.
- Third-party actions are pinned to full commit SHAs. The pins match the
  latest release at the time of writing.

## Decisions

- **Publish triggers:** manual dispatch plus `v*` tags, not every push to
  `main`. The owner asked for this so ordinary commits don't build images.
- **Release tag:** `v1.0.0-rc.1`, matching the `1.0.0-rc.1` image tag used in
  the deploy docs.
- **No `latest` tag:** UAT uses `:uat`, and releases use their explicit
  version. This avoids a moving tag that could hide which build is running.
- **Release assets:** `docker-compose.yml`, `env.example` and `SHA256SUMS`.
  GitHub strips the leading dot from `.env.example`, so the workflow stages
  it as `env.example`. The OCI archive is not attached yet, because the
  workflow pushes straight to GHCR.
- **v1.0.0-rc.1 correction:** the first release attached `default.env.example`
  with a checksum line for `.env.example`, so verification would have failed.
  I replaced the assets with the corrected names and checksums, without moving
  the tag.
- **Permissions:** the workflow default is `contents: read`. Only the publish
  job gets `packages: write` and `contents: write`. No secrets beyond the
  built-in `GITHUB_TOKEN`.
- **Go version:** CI and the release test job use Go `1.26.x`, matching the
  Dockerfile. The Go-via-Docker skill still mentions 1.24, which is out of
  date.
- **Deferred:** image signing (cosign) and SBOMs.

## Milestone: pinned CI actions

- **CI action pins:** the `Test` workflow (`.github/workflows/test.yml`)
  actions (`actions/checkout`, `actions/setup-go`) were updated from version
  tags to exact commit SHAs so a workflow run can no longer be silently altered
  by an upstream tag move.
