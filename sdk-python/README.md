# QuollCall Python SDK

Consent-aware telemetry and feedback client for [QuollCall](../README.md), speaking wire protocol v1. It matches
the Go SDK in `../sdk`: same protocol, same on-disk identity, same consent and scheduling rules.
MIT licensed. Python 3.10+, one runtime dependency (`cryptography`, for Ed25519). Synchronous; no asyncio, no
subprocess, no import-time side effects. Every bound and timing is in
[limits](../docs/limits.md).

```python
from quollcall import Client, Config, Feedback

client = Client(Config(
    product="example",                       # slug created in the collector dashboard
    version="1.0.0",
    origin="https://collector.example.com",  # required: your collector; there is no default
    data_dir="./data",
    deployment="docker",
))
client.set_metrics_provider(lambda: {"repositories_total": 12})
client.set_errors_provider(lambda: {"operation_failed": 2})
client.set_consent(level=2, policy_version=1)   # the app owns consent; level 0 withdraws
client.start()
...
client.stop()

client.send_feedback(Feedback(type="feature_request", subject="Idea", message="It would be useful to..."))
preview = client.preview_telemetry(level=2, policy_version=1, metrics={"repositories_total": 12})
```

## Behaviour

- **Off by default.** Until `set_consent` gives a positive level there is no network request, identity, proof of
  work or provider call. `DO_NOT_TRACK=1` or `true` overrides any consent for automatic reporting (not for
  explicit `send_feedback`). Invalid consent values disable reporting.
- **Withdrawal** (`set_consent(0, 0)`) stops scheduling, closes the in-flight request's socket and discards any
  provider result still being computed. Python cannot interrupt a running callback, and a request the collector
  already received may still be stored. A pending connect can take up to 5 s to give up.
- **Schedule:** report after consent, then every `interval` (default 24 h) plus up to 10 % jitter (max 1 h);
  restarts of the same version within `min(interval, 1 h)` are coalesced; a version change or re-consent reports
  at once; `Retry-After` defers the next report across restarts. The worker is one daemon thread; there are no
  queues, and reports never overlap. Delivery is logged on the `quollcall` logger and never raised into the
  application: `INFO` when the collector accepts a report, `WARNING` naming the failure when delivery could not be
  confirmed (including the HTTP status and collector code), and nothing at all for a `CancelledError` caused by a
  consent change or `stop()`. Messages carry only the outcome and an exception class name, never payloads or the
  installation identifier.
- **Providers** run on the worker thread, only under positive consent. Return a small fresh snapshot (at most 50
  entries, metric names `[a-z][a-z0-9_]*`, numbers up to 1e12, booleans or label-like strings) and finish
  promptly. Do not call `stop()` from a provider. An exception skips that report.
- **Errors** (`quollcall.QuollCallError` subclasses): `ConfigError` (constructor), `PayloadError`,
  `BusyError` (more than 4 concurrent feedback sends), `ResponseError` (`status`, `code`, `retry_after`),
  `DeliveryUncertainError` (may still have been stored; tell the user before resending), `DifficultyError`,
  `ProofError`, `IdentityError`, `CancelledError` (timeout or withdrawal before anything could have been stored).
- **Timeouts and retries:** up to three attempts with identical signed bytes. A `send_feedback(timeout=...)`
  deadline or a withdrawal that fires after a request may have reached the collector (a 429/5xx, a dropped
  connection, an unread or truncated response body) raises `DeliveryUncertainError`, never `CancelledError`; so
  does running out of attempts after a 429/5xx (its `status` and `retry_after` are copied, and the response is
  `__cause__`). Definitive 4xx responses are raised at once as `ResponseError`. The deadline is checked between
  phases and also aborts the socket, including while a response body is being read, but connection set-up is
  only bounded by the 5 s connect timeout, and DNS resolution is not bounded by it at all (a hostname lookup can
  block for as long as the resolver's own retry schedule allows). A deadline that fires before any byte of the
  request has been written stays `CancelledError`; once the request has been transmitted it is
  `DeliveryUncertainError`.
- **Fork safety:** after `fork()` (gunicorn, multiprocessing) call `start()` in the child. Several processes sharing one
  `data_dir` share one identity; each re-reads `schedule.json` before sending so a sibling's recent report wins.
  This is best effort, not a lock, so prefer starting the client in one process.
- **Identity** is stored exactly as the Go SDK does (`<data_dir>/quollcall/<product>/identity` raw 32-byte seed,
  mode 0600, plus `proof.json` and `schedule.json`), so an app can switch SDK languages without a new identity.
  It is created lazily with an atomic hard link, never regenerated after corruption (raises `IdentityError`), and
  never derived from the machine. Hard links must be supported by the filesystem.
- **Proof of work** is pure Python: about 0.7 M hashes/s measured once on x86-64, so the default difficulty 22
takes
  about 6 s once per installation (the nonce is saved). That figure is a local measurement, not a CI
  benchmark. Bounded by `proof_timeout` (45 s) and `max_proof_hashes`.
  It holds the GIL in short slices on the worker thread (or the thread calling `send_feedback`).
  Set `Config(difficulty=...)` lower only if your collector allows it.
- **Transport:** `http.client` only, TLS verified with the system store (Alpine needs `ca-certificates`), no
  redirects, no proxy support (`HTTP(S)_PROXY` is ignored), 5 s to connect, 8 s per request, responses capped at 8 KiB.

## Development

```sh
scripts/test.sh                      # unit tests in python:3.13-alpine (pass an image to choose another)
scripts/interop.sh                   # real Go collector + Go SDK cross-check (docker)
scripts/smoke.sh                     # build, install and import the wheel (docker)
pip install .                        # local install; not published to PyPI
```
