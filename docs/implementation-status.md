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

- **Optional admin origin:** when unset, form origin checks are disabled while
  CSRF tokens remain required. The dashboard and startup logs warn about origin
  checks, proxy cookie security and notification links. The simple Compose
  example documents both optional URL settings.

- **Dashboard form origins:** when a browser omits Origin, accept a single
  same-origin Referer together with the existing CSRF token. An explicit Origin
  remains authoritative when an admin origin is configured.

- **Optional collection URL:** `QUOLLCALL_PUBLIC_URL` can be omitted. A supplied
  value is still validated, and the dashboard hides its Collection URL row
  when the setting is empty.

- **Data directory initialization:** Compose runs a short-lived Alpine helper
  with only the ownership capability to prepare an empty root-owned bind mount.
  It leaves non-empty directories and their contents untouched. The separate
  helper keeps this compatible with already-published QuollCall images.

- **Simple Compose example:** the README quick start now uses credentials in
  `examples/simple/docker-compose.yml`, displays the YAML inline and publishes
  ports 8080 and 8081 on all interfaces, as requested. The README warns that
  this is for trusted networks.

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

## Milestone: admin UI redesign ("Station Timetable")

- **What changed:** the private dashboard now has a new visual world, chosen
  by the user: a yellow timetable band, white sheet, ruled tables, status
  stamps, and version adoption drawn as a route line. Product context is in
  `PRODUCT.md`, the design system in `DESIGN.md`, and the direction contract in
  `.impeccable/surfaces/`.
- **Navigation (user-approved restructure):** the long home page is split
  into three:
  - **Products** (`/`): a table showing reporting in the last 7 days and
    unread feedback.
  - **System** (`/system`): storage, backups and defaults for all products.
  - **API tokens** (`/tokens`).

  POST routes are unchanged; their redirects now point at the new pages.
- **Font:** Archivo (OFL-1.1, licence embedded as
  `web/archivo-OFL.txt`) is self-hosted at `/assets/archivo.woff2`. The CSP
  gained `font-src 'self'`; nothing is fetched from third parties.
- **Overview:** the page leads with reporting counts and the trend, beside a
  "Needs you" board (unread feedback, error increments in the window, stopped
  reporting). The overview handler now also loads the window's error summary.
- **Charts:** the SVG stretches to its container and its axis labels are
  HTML, so text no longer scales with chart width. Line charts have hover
  columns instead of dots.
- **Settings:** fields are grouped into Collection, Retention and Labels, with
  shorter labels and units. Product settings show the inherited system default
  as the placeholder. Alert destination fields show only for the selected type,
  using pure-CSS `:has()`.
- **Wording:** throughout, labels are shortened and redundant headings
  removed.
- **Copy-check test updates:** the tests asserting page text now look for
  "Reports" instead of "Telemetry snapshots" and "Observations" instead of
  "Metric observations". The token assertions moved to `/tokens`.
- **Deferred:** no dark theme, and no relative ("3 days ago") timestamps.
- **Finish-review fixes:**
  - **Distribution charts:** numeric buckets now sort by their lower bound.
    They were sorted as text, which put `1.0e+09` before `1.5e+08`.
  - **Bucket labels:** the dashboard shows them in the metric's units. The
    API labels are unchanged.
  - **Number formatting:** whole numbers get thousands separators, and chart
    maximums round up to a clean value.
  - **Headline metrics:** they show which headline environments they cover.
  - **Installation reports:** they render as name/value pairs instead of raw
    JSON, with zero error counts left out.
  - **Status stamps:** normal states are now plain text, so stamps mark only
    exceptions.
  - **Narrow screens:** the version route line becomes a station list, and the
    product tabs wrap instead of being clipped.
  - **Detector:** `flat-type-hierarchy` is suppressed for `dashboard.html`,
    because the tight type scale is intentional for an Operate surface.

## Milestone: operator sign-in

- The private dashboard now uses a server-rendered sign-in form in the
  Station Timetable design. Operators return to the page and filters they
  opened, and can sign out from the dashboard header.
- Sessions are held in memory for up to eight hours, capped at 256 active
  sessions, and cleared at restart. Sign-out revokes the current session.
  Login keeps the existing Argon2id verification and throttling. Browser
  forms use same-origin checks and a CSRF token tied to the login form or
  session. HTTPS origins get Secure cookies, including behind a configured
  private TLS proxy. The admin API continues to use Bearer tokens.
- Docker test and vet checks passed with 30 tests passed and two opt-in
  tests skipped. Chromium verified desktop and mobile rendering, focus,
  credential errors, the return link and sign-out. The final visual review
  ran inline because the project hook blocked the separate reviewer.

## Product deletion (settings page)
- Added a "Delete this product" disclosure at the bottom of product settings. The operator must type the exact product name, then press a large red button. `POST /products/{slug}/delete` checks the name and deletes the product and all its data in one transaction. Decision: confirmation matches the display name (as requested), not the slug.

## Feedback inbox actions
- Opening new feedback marks it read. Mark unread and Archive return to the inbox; archived messages can be unarchived to read. The status selector is removed, while priority, tags and notes remain editable. The API's GET behavior is unchanged.
- Docker test and vet checks passed: 32 tests passed, two skipped.
