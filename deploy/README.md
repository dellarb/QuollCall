# Deploy QuollCall

The Compose service uses one container, two loopback host mappings, and
the bind mount `./data:/data`. The AMD64 and ARM64 binary is built with
CGO disabled. The image runs as UID/GID 65532 with a read-only root,
no added capabilities, and HTTP `/healthz` on the public listener.

## Install locally

Pull the published image (AMD64 and ARM64), or build it from the source
checkout:

```sh
docker pull ghcr.io/dellarb/quollcall:1.0.0-rc.1
# Or from the source checkout:
docker build -t ghcr.io/dellarb/quollcall:1.0.0-rc.1 .
```

Copy the compose file and example environment into your deployment directory
(such as `/opt/quollcall`). The commands below also work from `deploy/` in
the source checkout.

```sh
install -m 600 .env.example .env
```

Compose uses a short-lived Alpine container to set up a new, empty root-owned
`data` directory with mode 700 and the configured UID/GID. Existing non-empty
directories are not changed; ensure they are writable by the configured UID/GID.
The first startup also pulls the Alpine image.

Set `QUOLLCALL_ADMIN_PASSWORD` in `.env` to a unique password of 12 or more
characters, between single quotes. The server hashes it with Argon2id at
startup and keeps only the hash in memory. `.env` then holds the plain
password, so keep it private (mode 600). If you prefer not to store the
password, set `QUOLLCALL_ADMIN_HASH` to the output of
`docker run --rm -it ghcr.io/dellarb/quollcall:1.0.0-rc.1 hash-password`
instead. Set exactly one of the two.

Set `QUOLLCALL_ADMIN_USER` to the operator's username. Optionally set
`QUOLLCALL_ADMIN_ORIGIN` to the exact browser-facing dashboard origin, without
a trailing slash. When unset, form origin checks are disabled and a warning
appears in the dashboard and logs; CSRF token checks remain enabled. Behind an
HTTPS proxy, set it to the HTTPS origin so cookies have the Secure flag.
Otherwise notification links use localhost and cookies may lack that flag.
`QUOLLCALL_PUBLIC_URL` is optional. When set, it must be the valid public
collection origin shown to operators; omit it to hide the Collection URL row.
Startup rejects missing or invalid admin credentials.

```sh
docker compose up -d
curl --fail http://127.0.0.1:8080/healthz
docker compose exec -T quollcall /quollcall healthcheck
```

Sign in to the private admin interface and create your first product. Use
**Sign out** in the header to end the current browser session. Sessions expire
after eight hours and are cleared on service restart. Restart the service to
apply a username or password change.
[Open the loopback dashboard](http://127.0.0.1:8081/)

## Public and private routing

Point the public HTTPS host or Cloudflare Tunnel to **port 8080 only**.
Route exact v1 ingestion endpoints and the minimal health check. Bypass
caches, deny unrelated routes, restrict request bodies at the edge (16 KiB
telemetry, 32 KiB feedback), and apply request/network rate controls. Minimize
IP logging at the edge. Cloudflare and reverse proxies remain separate
infrastructure privacy boundaries.

Access port **8081 privately**, for example by SSH port forward or a trusted
TLS reverse proxy over a private network. Admin credentials must travel over
trusted transport. Configure the actual HTTPS browser origin when terminating
TLS at a proxy so form origin validation and secure session cookies work.
Never expose the private listener through the public tunnel or proxy route.
If a proxy is itself a container, connect it to an explicit private Docker
network and use service addressing for just the listener it serves.

By default QuollCall rate-limits by TCP peer address. Behind a shared proxy
this means one shared IP bucket. To use the proxy-provided client IP instead,
configure its exact trusted CIDR in `QUOLLCALL_TRUSTED_PROXIES` and ensure the
proxy sanitizes or correctly appends `X-Forwarded-For`, with direct access to
the backend restricted. The collector walks the chain from the nearest trusted
proxy to the first untrusted address and keeps IPs only in memory.
If edge controls can enforce the desired client limits, prefer minimizing
forwarded addresses and tune the proxy's shared bucket consciously.

## Settings and alerts

Use `.env.example` for infrastructure defaults. Host port and UID/GID
overrides are Compose inputs. If changing the in-container ports, also
update the service's container-side mappings. Make the data mount writable by
the chosen non-root UID/GID and keep it private. Database and backup paths
must be writable and should normally be under `/data`. Production per-product
limits, retention, proof difficulty, metrics, feedback types, alerts, API
tokens and backup scheduling live in SQLite and are managed in the dashboard.

`QUOLLCALL_MAX_CONCURRENT` and `QUOLLCALL_MAX_REGISTRATIONS_PER_HOUR` can
tighten the hard caps of 32 and 500. There is no server-wide request rate.
Each client (one IPv4 address or one IPv6 /64) may send
`QUOLLCALL_MAX_REQUESTS_PER_MINUTE` requests per rolling minute, default 5,
maximum 600. Behind a proxy, set `QUOLLCALL_TRUSTED_PROXIES` as described
above, or every client shares one bucket and the whole service is limited to
that many requests per minute. The default per-identity and per-IP policies
remain independent.
`QUOLLCALL_LOG_LEVEL=off` is the default. `access` emits only a fixed route
name, numeric status and timing.

Add an alert destination under the product's Settings, or create a reusable
connector under **System → Connectors**. Under **Product Settings → Alerts**,
choose a named connector or **Use system default**. Products using the default
follow changes to that selection. Each product sets its own events and feedback
fields. The shared connector sends alongside any product-specific destinations.
Existing products start with no shared connector. Before deleting a connector,
change any products that select it by name and move the system default if any
products follow it.

The URL and credential are write-only in the form. The URL must be HTTP(S),
with HTTPS recommended when sending private data outside a trusted network.
An administrator can target internal URLs for private services. Use trusted endpoints and restrict
outbound network access in your infrastructure as appropriate. QuollCall
does not follow redirects.

- **Webhook** sends JSON to the exact URL. It includes a stable alert ID in
  the body and `Idempotency-Key` header. If the endpoint requires auth, use
  the token as Bearer or set an explicit `X-…` header. Receivers should
  deduplicate by ID. Ambiguous delivery can produce another request.
- **ntfy** posts text to the configured base URL plus one topic path segment
  using optional Bearer auth. It sets `Title` and `Click`. An ambiguous
  transport failure has unknown status because ntfy provides no corresponding
  idempotency guarantee. [ntfy publish documentation](https://docs.ntfy.sh/publish/)
- **Mammoth Mail** posts to `/v1/send` on the configured base URL. Supply an
  Owner-scoped API key, inbox ID, recipient, and optional allowed sender.
  QuollCall uses Mammoth's idempotency header. Accepted means the service
  accepted or queued the message. It does not indicate provider delivery.

New feedback is selected for a new destination. Other events are opt-in.
By default feedback alerts send the subject, category, product and private
link. Full message, reply address, and metadata each have a separate opt-in.
Up to two workers send alerts, with a bounded queue and up to three HTTP
attempts per destination. A full queue or service interruption can drop an
alert while retaining the feedback. Delivery states appear in the dashboard.

## Upgrade, move and restore

Backups are SQLite-consistent snapshots created using `VACUUM INTO`.
The default interval is 24 hours and the default retention is 14 snapshots
in `/data/backups`, separate from raw data retention. The dashboard shows the
successful and failed backup timestamps and supports an immediate backup.
Database and backup directories can contain credentials and feedback.
Keep access restricted. External offsite backup and disaster recovery are
operator responsibilities.

Leave disk headroom for the SQLite database and freelist, WAL, temporary
snapshot and retained backups. The default logical database limit is
5,000,000,000 bytes. Capacity recovery prunes oldest telemetry snapshots in
bounded batches while preserving feedback. SQLite can reuse free pages without
shrinking the file. An oversized WAL or an inability to reclaim space can
temporarily return 503. Storage status is shown on the dashboard. Budget for
at least one additional full snapshot during rotation, plus WAL headroom.

**Upgrade.** Take and verify a snapshot. Load the new image, change the
pinned image tag in Compose, and recreate the container. Migrations apply
at startup. A downgrade can require restoring the pre-upgrade snapshot.

**Move.** Stop with `docker compose stop`. Copy the entire deployment directory
including `.env`, `data`, SQLite side files, and ownership to the new host.
Load the same image there, set the actual private origin if it changed and run
`docker compose up -d`. Confirm the health check, private login,
and representative data/API access.

**Restore.** Stop the service. Keep a cold copy of the current database,
including any side files, before overwriting anything. Copy the chosen
verified backup to `data/telemetry.db` with permissions 0600 and the
configured service ownership. Remove or move aside any old
`telemetry.db-wal` and `telemetry.db-shm` from the restore path while
the service is stopped. Start and check your expected rows and settings.

The filenames above assume the example database path. Never back up a running
WAL database by copying its main file alone. A snapshot can contain data that
has since been deleted from the active database.

## Published images and releases

The `Release` workflow (`.github/workflows/release.yml`) publishes images to
`ghcr.io/dellarb/quollcall`. It runs the Go checks first and never runs on
ordinary commits.

- **UAT build:** run `Release` manually from the Actions tab (Run workflow).
  Pick the branch, tag or commit to test. It pushes `:uat` and
  `:sha-<commit>`.
- **Release:** push a tag such as `v1.0.0-rc.1`. It pushes `:1.0.0-rc.1` and
  `:sha-<commit>`, then creates a GitHub Release with `docker-compose.yml`,
  `env.example` (the `deploy/.env.example` file) and `SHA256SUMS` attached. Tags containing a hyphen are marked
  as pre-releases.

Both the release image and the UAT image are multi-arch (AMD64 and ARM64).

To build a local OCI archive instead, use Buildx with OCI export support:

```sh
mkdir -p dist
docker buildx build --platform linux/amd64,linux/arm64 \
  -t ghcr.io/dellarb/quollcall:1.0.0-rc.1 \
  --output type=oci,dest=dist/quollcall-1.0.0-rc.1.oci.tar .
```
