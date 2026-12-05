# Privacy

QuollCall collects pseudonymous telemetry from reporting installations. The
Go and Python SDKs default to consent off. Until the app enables reporting there is no
network request, identity generation, proof calculation or automatic metric
calculation. `DO_NOT_TRACK=1` or `true` also suppresses automatic reporting.
Withdrawal stops future automatic work and cancels in-flight HTTP where
possible. A submission already delivered to the collector can still be stored.

Each product installation's private key stays on the app's disk. The
collector stores the public key and its SHA-256 fingerprint separately per
product. The key is stable across restarts and moves. A process session ID
changes across app process restarts. Product, app version, signed timestamp,
UTC receipt time, consent level/policy version, and session ID accompany
telemetry. Environment defaults to `self-hosted`. Platform and uptime are
optional and excludable, deployment is app-supplied. Validated metric values
and cumulative error codes are also stored when provided. No raw logs, stack
traces, prompts, email bodies, hostnames, hardware IDs or account identifiers
are collected by the SDK. Stable metric names and numeric or categorical
values can still encode sensitive information. The app developer decides what
to send and must disclose and minimize it.

Feedback is sent only on an explicit action. It uses the same key without
enabling automatic telemetry. A message and optional subject, reply address,
and approved context can contain personal information. The app should show
that content before sending. Feedback does not include the application's
automatic metrics. Administrators can configure notifications. By default they
contain product, subject/category, and a private link. Full message, metadata,
and reply address each require a separate destination opt-in. Subject text
can itself contain personal information.

The collector uses peer IPs in memory for bounded abuse controls. It can use
a forwarded IP only when the immediate peer is configured as trusted. It
does not persist those IPs, forwarding headers, user agents, or raw request
bodies. Request logs are off by default. Optional logs use fixed event and
route names, numeric statuses, and timings. The reverse proxy, Cloudflare,
and other infrastructure may independently process and retain network
information. Operators should minimize edge logging and publish their own
infrastructure disclosure.

Telemetry snapshots and feedback have independent retention with 365-day
defaults. An unblocked inactive identity expires after the configured
identity retention period once it has no retained snapshots. A blocked
identity stays until unblocked or explicitly deleted, within the product's
identity cap. Deleting an installation removes its snapshots and preserves
feedback. Expiring an inactive identity likewise keeps its feedback, which
then no longer links to an installation page. Feedback deletion is a separate
private action. Accepted request digests, IDs, fingerprints, and receipt times
remain for up to 24 hours and are then removed by the periodic maintenance
pass, at 10,000 rows per minute, so a backlog can outlast that window.
Admission timestamps are kept for an hour. Capacity pruning removes oldest
telemetry snapshots only. Alert delivery records are kept for 90 days.
Backups expire on a separate schedule and can temporarily include data
deleted from the live database.

SQLite runs with `secure_delete`, so deleted pages are overwritten rather
than left in the database file. That does not extend to files the operator
has copied, to the write-ahead log before a checkpoint, or to backups made
before the deletion.

Protect database files, snapshots, app identity directories, and any
destination credentials through normal file permissions and trusted hosts.
Private dashboard and API access require authentication and trusted HTTPS
transport or a private tunnel. The SDK reset procedure only changes future
identity. The collector has no public deletion endpoint and does not report
its own telemetry.
