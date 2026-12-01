# QuollCall

![Status: Development](https://img.shields.io/badge/status-development-red?style=for-the-badge)

> [!CAUTION]
> **Development build — public test.** QuollCall is under active development
> and is being opened to the public for early testing. Expect breaking changes
> and incomplete features. Do not rely on it for production data yet.

QuollCall collects opt-in installation telemetry and explicitly submitted
feedback for self-hosted software. It runs as one Go binary in one container
with SQLite. Tiller Router and Mammoth Mail can integrate with the same public
protocol used by any other product.

The private dashboard shows reporting installations, version adoption,
metric charts, observed error increments and a feedback inbox. Operators can
create products, configure collection, triage feedback, manage API tokens and
take consistent SQLite backups. Metrics and error codes are discovered from
approved reports. Headline metrics are selected by the operator.

## Local quick start

The simple Compose setup uses a username and password in the file and publishes
both ports on all network interfaces. Replace `change-this-password` with your
own password (12 or more characters), and use this example only on a trusted
network.

```yaml
services:
  quollcall:
    image: ghcr.io/dellarb/quollcall:1.0.0-rc.1
    environment:
      QUOLLCALL_ADMIN_USER: operator
      QUOLLCALL_ADMIN_PASSWORD: change-this-password
    ports:
      - "8080:8080"
      - "8081:8081"
    volumes:
      - ./data:/data
    restart: unless-stopped
```

Save this as `examples/simple/docker-compose.yml`. From the source checkout,
build the image and prepare its data folder:

```sh
docker build -t ghcr.io/dellarb/quollcall:1.0.0-rc.1 .
cd examples/simple
sudo install -d -o 65532 -g 65532 -m 700 data
```

Start the service and check it.

```sh
docker compose up -d --pull never
curl --fail http://127.0.0.1:8080/healthz
```

Open the private dashboard at [http://localhost:8081/](http://localhost:8081/),
sign in as `operator` with your password, and create a product with slug
`example`.

Run the independent Go consumer with Go 1.26 or newer. It reports only when
opted in and sends the sample feedback after turning reporting off.

```sh
cd examples/consumer
go run . -server http://127.0.0.1:8080 -local-http -product example \
  -opt-in -for 60s -feedback 'This feedback was submitted explicitly.'
```

See the [deployment guide](deploy/README.md) for release artifacts, private
proxy setup, backup restore, and moving an installation.

## Testing

```sh
scripts/test                  # whole suite, short summary on stdout
scripts/test TestSDK          # filter (passed verbatim to go test -run)
scripts/test --exact TestVectors
scripts/test --last           # reprint the newest summary
scripts/test --full TestVectors
scripts/test --prune --keep 20
```

Detail goes to `dist/test-runs/<run>/` (`latest` links the newest):
`summary.txt`, `failures.txt` with source lines, `detail/<package>/<Test>.log`,
`raw.log`, `meta.txt`, `tests.txt`, and a `history.tsv` ledger one level up.
Read those instead of re-running. The runner uses a local Go 1.26+ if present,
otherwise the pinned `golang:1.26-bookworm` container with no network; set
`QC_ENGINE=local|docker`, `QC_TIMEOUT` (seconds) or `QC_RACE=1` to override.
Each package's test binary is built with `go test -c` (relinked only when
sources change), vetted, and run in the same container, with the container's
`/tmp` on tmpfs. Sizing comes from the machine and every value can be
overridden: `QC_WORKERS` (default CPU count; test parallelism and CPU cap),
`QC_MEM_MB` (default half of RAM), `QC_TMPFS_MB` (default min(1024, mem/8),
`0` disables), `QC_CACHE` (module and build cache, default `../.build-cache`).
The 20 `internal/server` tests call `t.Parallel()`; they use private
`t.TempDir()` databases and `httptest` ports. Serial by design:
`TestSDKCancelAndDNT` (`t.Setenv("DO_NOT_TRACK")` is process-wide) and the
`protocol` and `sdk` tests (milliseconds; those packages run as their own
processes alongside `internal/server`).
`scripts/selftest` checks the runner itself offline. Load and calibration
tests stay skipped unless `QUOLLCALL_LOAD=1` or `QUOLLCALL_CALIBRATE=1`.

## Integration and data

- Embed the headless Go SDK as `github.com/dellarb/quollcall/sdk`. The app
  controls consent, callbacks and feedback preview. [SDK guide](docs/sdk.md)
- Other clients can implement the Ed25519-signed v1 wire protocol.
  [Protocol and test vectors](docs/protocol.md)
- Read data or manage records through the private Bearer API.
  [Administration API](docs/admin-api.md)
- Interpret the dashboards as measurements of reporting installations.
  Counter gaps and lost history cannot be reconstructed.
  [Analytics definitions](docs/analytics.md)
- Stable installation IDs are pseudonymous. No IPs, user agents or raw
  telemetry request bodies are persisted. Explicit feedback may contain
  personal information. [Privacy details](docs/privacy.md)

QuollCall does not send its own telemetry. The SDK and protocol use the Go
standard library. Those two directories carry MIT licenses. The collector and dashboard are licensed AGPL-3.0-only. See [LICENSE](LICENSE) and the per-package
license files.

The release candidate uses a provisional proof difficulty. See
[measurements and Pi 4 procedure](../docs/benchmark.md) and
[implementation status](../docs/implementation-status.md).
