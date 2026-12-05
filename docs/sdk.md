# Go SDK

Import `github.com/dellarb/quollcall/sdk` as `quollcall`. The module also
contains the collector. The SDK and protocol use the Go standard library
and carry their own MIT licenses.

```go
client, err := quollcall.New(quollcall.Config{
    ServerURL: "https://collector.example.com", // collector origin; no default
    Product:   "example",
    Version:   "1.0.0",
    DataDir:   "./data",
})
if err != nil {
    // Surface the configuration error without preventing the app from running.
    return
}
client.SetMetricsProvider(func() map[string]any {
    return map[string]any{"requests_total": requests.Load()}
})
client.SetErrorsProvider(func() map[string]uint64 {
    return map[string]uint64{"provider_timeout": timeouts.Load()}
})
client.SetConsent(storedLevel, storedPolicyVersion)
client.Start()
defer client.Stop()
```

`New` rejects a missing `ServerURL`: the collector origin must be configured
explicitly. It accepts `https` anywhere and `http` only for loopback hosts
with `AllowLocalHTTP`. The origin may have no path (or `/`), query or
fragment.

The app stores consent, explains the fields it plans to send, and provides a
control that calls `SetConsent(0, 0)` on withdrawal. Positive levels and policy
versions are app-defined. Providers must return fresh, bounded snapshots and
finish promptly, since Go cannot interrupt an arbitrary callback. Do not call
`Stop` from inside a provider. `DO_NOT_TRACK=1` or `true` force-disables automatic
reporting. Creating or starting an opted-out client does no network, proof,
identity or provider work. Changing consent cancels automatic work and in-flight
HTTP where possible. A request that arrived can still be accepted.

Config optionally sets ServerURL, environment, deployment, interval (24h default),
platform/uptime exclusions and local proof limits. The client follows zero
redirects. Positive consent starts reporting, with a random session ID scoped
to the process. App versions are set
when constructing the client. Startup attempts for the same version are
coalesced with a guard of up to one hour across restarts. A version change or
re-enabling in the same process schedules a report, subject to backoff.
Periodic reports have up to 10% jitter, capped at an hour.

For preview, pass the proposed values to `PreviewTelemetry`. It returns the
data object with automatic metadata and a zero session-ID placeholder. The
envelope timestamp, signature, key, proof and submission ID only exist on a
permitted send. The preview does not call providers or write an identity.

On an explicit send action, the app can pass approved fields to
`client.SendFeedback(ctx, quollcall.Feedback{Message: message})`. Feedback
works with automatic reporting off and does not change consent or call
providers. Show the specific message, optional reply email, and any
context that will be sent. Telemetry data is excluded.

The client lazily publishes a 0600 identity under
`<DataDir>/quollcall/<product>/identity` using atomic creation on a filesystem
supporting hard links. The seed, saved proof and scheduling files are local
state. Preserve the directory on upgrades and moves. For a deliberate identity
reset or after cloning an installation, stop the application and remove that
product directory before starting the new instance. Removing local state
does not delete collector history. Shared data directories use the same key.

There are up to three attempts. Retryable responses are 429, 503, other 5xx and
delivery failures, with bounded backoff and the identical signed bytes. A
definitive insufficient-proof response can trigger one bounded adjustment with
a fresh body and submission ID; a requirement beyond `MaxDifficulty` returns
`ErrDifficulty`.
The proof deadline defaults to 45s and can be raised locally to 2 minutes.
Work uses one worker, at most 8 × expected hashes and at most 2^29 hashes,
whichever is smaller. The maximum supported difficulty is 26. Long retry
hints defer automatic work. There is no persistent submission queue.
Feedback delivery can be ambiguous after a connection failure. Surface that
uncertainty to the user before they decide to send a new message. A fourth
concurrent `SendFeedback` before an earlier one finishes returns `ErrBusy`.

| Error | Meaning |
|---|---|
| `ErrConfig` | invalid `Config` or collector origin |
| `ErrPayload` | the value would not validate or would exceed the body limit |
| `ErrNetwork` | delivery could not be confirmed |
| `*ResponseError` | a rejection, with `Status`, `Code` and `RetryAfter` |
| `ErrDifficulty` | the required proof exceeds `MaxDifficulty` |
| `ErrBusy` | too many feedback sends in flight |

A context error is returned unwrapped when the caller's deadline or
cancellation applies. See [limits](limits.md) for every timing and count.

For Tiller Router or Mammoth Mail, create a product in the private dashboard,
set the matching slug and pass app-owned consent and stable counters to these
same hooks. The standalone module in `examples/consumer` exercises the SDK
without importing server code.

## Python SDK

`sdk-python/` is a native Python 3.10+ client with the same protocol, consent
rules, identity files and scheduling as the Go SDK (see
[sdk-python/README.md](../sdk-python/README.md)). It shares the identity
directory format, so an application can move between SDKs without a new
installation identity. Differences: Python cannot interrupt a running provider
callback, a DNS lookup, or a pending connect (bounded by the 5 s connect
timeout; DNS resolution is not bounded by it and can block far longer), proxy
variables are ignored, and
the proof of work is slower (about 6 s on average at difficulty 22 with about
0.7 M hashes/s on x86-64; that figure is a one-off local measurement, not a CI
benchmark), computed once per installation. See [limits](limits.md). The
`origin` setting has no default. A feedback timeout
or withdrawal raises `CancelledError` only when nothing could have reached the
collector; once a request may have been stored (including during back-off after
a 429/5xx, or while reading the response body) it raises
`DeliveryUncertainError`.
