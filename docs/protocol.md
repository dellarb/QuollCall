# QuollCall wire protocol v1

The public listener answers three routes. Send HTTPS POST requests to exactly
`/v1/telemetry` or `/v1/feedback`, with no query, encoded path characters, or
content encoding other than identity. `GET /healthz` returns
`{"status":"ok"}` and no internal detail. `GET /` returns a 307 redirect to
the operator's configured public URL, or 404 when none is set. Every other
path and method on the public listener is a 404 or 405.
Use `Content-Type: application/json` with optional UTF-8 charset. Body limits
are 16 KiB for telemetry and 32 KiB for feedback.

The body is one UTF-8 JSON object. Reject duplicate keys at every level
(including equivalent escaped keys), lone Unicode surrogates, trailing
documents, depth greater than eight (root depth zero), and numbers outside
finite binary64. Field names are case sensitive. Ignore unknown fields unless
reserved for explicitly unsupported features. Required and recognized optional
fields cannot be null.

| Envelope field | Type and encoding |
|---|---|
| product | 1–48 ASCII lowercase alphanumerics/hyphens, alphanumeric at both ends |
| version | 1–64 ASCII alphanumerics or `.+_-`, begins alphanumeric |
| timestamp | Canonical UTC RFC 3339, literal Z, optional 1–9 fraction digits without trailing zeroes |
| public_key | Standard padded RFC 4648 base64 of the raw 32-byte Ed25519 public key |
| proof | Canonical decimal uint64 string, no leading zeroes except `"0"` |
| submission_id | 16 cryptographically random bytes encoded as 32 lowercase hex characters |
| data | Endpoint-specific object described below |

Set exactly one `X-Signature` header to standard padded RFC 4648 base64 of the
64-byte Ed25519 signature. Sign exactly ASCII
`quollcall/v1\nPOST\n<path>\n` followed by the transmitted raw body. Each
`\n` is byte 0x0a and neither the header values nor a re-encoded JSON body are
included. The receiver derives the identity from the full lower-case hex
SHA-256 of the raw public key, scoped to the product.

## New-identity proof

Hash the following concatenation with SHA-256. Count zero bits starting with
the high bit of the first digest byte. Use at least the required number.

1. ASCII `quollcall/v1/pow` followed by byte 0x00.
2. One unsigned byte containing product byte length, then the ASCII product.
3. The 32 raw public-key bytes.
4. Eight unsigned big-endian nonce bytes.

Reuse the nonce for the product/key. Registered identities remain valid at
their admitted difficulty: the collector records the difficulty each identity
was admitted at but does not re-check proof on later submissions, so raising a
product's difficulty affects only new identities. Default difficulty is
provisionally 22 and the v1 server range is 0–26. Never let a remote
requirement expand local work bounds.

Known-answer fixture (test key only):
- Ed25519 seed hex `000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f`
- Public key hex `03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8`
- Fingerprint `56475aa75463474c0285df5dbf2bcab73da651358839e9b77481b2eab107708c`
- Product `demo-product`, nonce 15721, hash `000b607d51cd8670d3e276d73aceded33e568c4de08ec08ade22fd61cc3f7a09` (12 zero bits).
- Body bytes `{}`, telemetry path, signature `jZ51ypPoEcPg2xGpl4anGYu54XSXvAqVTJP7rngKvk6a2jgPfZIP7hNndhBpbS8tJ5GdvJW4XvfB/FE+cuGuBw==`. This fixture tests framing only. An actual request requires the envelope.

## Endpoint data

Example telemetry data:

```json
{"consent_level":1,"consent_version":1,"session_id":"0123456789abcdef0123456789abcdef","environment":"self-hosted","platform":"linux/amd64","deployment":"docker","uptime_seconds":400,"metrics":{"requests_total":120,"fallback_enabled":false},"errors":{"provider_timeout":2}}
```

Consent fields are required JSON integers, level 1–2147483647 and version
0–2147483647. Session ID follows submission ID encoding but is reused for a
process session. Optional environment (default `self-hosted`) and deployment
labels are 1–32 ASCII lowercase alphanumerics/underscores/hyphens, beginning
alphanumeric. Platform is two 1–15 ASCII lowercase alphanumeric components
separated by slash. Uptime and error counters are integers in [0, 2^53−1].
Metrics and error maps each allow at most 50 keys. Keys start with a lowercase
ASCII letter followed by up to 63 lowercase ASCII letters, digits or
underscores. Metric numbers have magnitude at most 10^12. Boolean and
allowlisted categorical values retain their types. The collector drops
disallowed categories, disabled metrics and type mismatches. Structurally
invalid values are errors. Environment cardinality is capped at 32 and metric
names and error codes at 250 each per product. Versions are capped at 1,024
per product; the least recently seen version is evicted to make room for a new
one. See [limits](limits.md) for every bound.

Example feedback data:

```json
{"type":"bug","subject":"Sync stops","message":"Sync stops after the update.","metadata":{"platform":"linux/arm64"}}
```

Type defaults to `general` and may be `bug`, `feature_request` or `general`
unless the operator allows a different set of labels. Required message has
1–5,000 Unicode code points and must have at least one non-whitespace character.
Subject has at most 200 code points and no control characters. Reply email is
optional, a single address without a display name (254 bytes max). Optional
metadata accepts documented string labels (`platform`, `environment`,
`deployment`); unknown keys are ignored. Nonempty `attachments` are rejected.

## Time, retries and responses

New requests must be at most 15 minutes old and at most 5 minutes ahead.
The server uses its UTC receipt time for activity. An authenticated, unchanged
retry of an accepted body can return the original success for 24 hours, after
checking if the identity is blocked. Endpoint and product scope the ID along
with the identity. Duplicate retries never create a new record. A different
body with the same scoped ID receives 409. Keep the same bytes and signature
after ambiguous delivery. Change the ID if adjusting the proof after a
definitive 422. Clock errors require correcting the client clock.

Success is HTTP 201 with `{"status":"accepted"}` (including exact retries).
Errors have `{"code":"..."}` and may provide the following details.

| HTTP | Code | Detail |
|---|---|---|
| 400 | invalid_request, invalid_payload, timestamp_out_of_range | Fix request or clock |
| 401 | invalid_signature | Check key and framing |
| 403 | unknown_product, blocked, ingestion_disabled | Stop automatic retries |
| 409 | submission_conflict | A different body already used this ID |
| 413 | payload_too_large | Reduce body |
| 415 | unsupported_media_type | Send uncompressed JSON |
| 422 | insufficient_proof | Integer `required_difficulty` |
| 429 | rate_limited | Integer-seconds `Retry-After` |
| 503 | unavailable | Retry within budget |

Defaults are one telemetry and five feedback requests accepted per identity
per rolling hour, five new registrations and five feedback requests per peer
IP per rolling hour, and five requests of any kind per peer IP per rolling
minute. IPv6 peers are grouped by /64. A server-wide new-registration limit
also applies. Endpoint version is in the path. Unknown fields may be added
compatibly. Success conveys no collection settings.
