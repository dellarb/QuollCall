# Proof calibration and local intake exercise

Both exercises are optional and opt-in: they run only with
`QUOLLCALL_CALIBRATE=1` or `QUOLLCALL_LOAD=1`, so `scripts/test` skips them.

## Proof of work

Measured in the Go 1.26.11 Linux/AMD64 container on an Intel Core i5-8400 at a
nominal 2.80 GHz. Go used one logical CPU. The benchmark hashes the real v1
framing and counts leading zero bits. The solve test uses 16 fixed test keys
with the bounded single-worker grinder the SDK uses.

| Measure | Result |
|---|---:|
| SHA-256 nonce iteration | 367.4 ns |
| Equivalent throughput | 2.72 million nonces/s |
| Calculated expected time at 22 bits on this host | 1.54 s |
| 22-bit solves, min / p50 / p95 / max | 0.091 / 1.790 / 6.761 / 6.761 s |
| Steady-state allocations | 0 per nonce |

Run it again from the repository:

```sh
QUOLLCALL_CALIBRATE=1 go test ./protocol \
  -run '^TestProofCalibration$' -bench '^BenchmarkProof$' \
  -benchtime=5s -count=1 -cpu=1 -v
```

The default difficulty of 22 remains provisional for the Pi. A five-second
expectation at 22 bits corresponds to about 839,000 nonces/s. The x86 result
does not establish Pi throughput, and the 16-solve p95 is the largest observed
sample.

## Raspberry Pi 4 procedure

On a physical Raspberry Pi 4 running an ARM64 Linux build, run the following
from the repository with Go 1.26 and a stock or recorded power/cooling setup.

```sh
uname -m
lscpu
go version
GOMAXPROCS=1 QUOLLCALL_CALIBRATE=1 go test ./protocol \
  -run '^TestProofCalibration$' -bench '^BenchmarkProof$' \
  -benchtime=5s -count=1 -cpu=1 -v
```

Use the measured nonces/s and choose the supported integer difficulty nearest
`log2(5 × nonces/s)`. Record the CPU model, operating system, Go version,
temperature or throttling observations, and the solve distribution. Re-run the
solve test with the calibrated default when it differs. Physical Pi 4
validation is outstanding and required before calling the default
production-calibrated.

## Collector exercise

The same host and Go version served 4,000 signed telemetry reports from 1,000
installations across four historical windows, plus 100 signed feedback
submissions. Eight workers hit the real loopback HTTP listener and SQLite
database. Test-clock admission advanced in batches of up to 80 requests, so the
wall rate measures the harness, separate from the production
request/admission limits. The fixture used zero-bit enrolment to isolate
collector throughput. Separate adversarial tests enforce the request,
concurrency, registration and catalogue limits in [limits](limits.md).

| Measure | Result |
|---|---:|
| Accepted / wall time | 4,100 / 27.67 s |
| Observed harness rate | 148.2 req/s |
| Per-request p50 / p95 / p99 | 37.9 / 139.0 / 224.2 ms |
| Overview query | 53.2 ms |
| Counter-delta query | 48.1 ms |
| SQLite file / WAL | 4,321,280 / 4,251,872 bytes |
| Go heap allocated after GC | 999,512 bytes |

The overview reported 1,000 distinct installations and 100 unread feedback
items. The counter query found 3,000 comparable intervals. These are local
measurements on a representative fixture; actual results vary with dataset,
disk, proxy and workload. The heap figure excludes OS and database file cache
memory.

```sh
QUOLLCALL_LOAD=1 go test ./internal/server -run '^TestLocalLoad$' -count=1 -v
```
