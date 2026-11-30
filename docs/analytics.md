# Analytics definitions

All observation times use collector receipt in UTC. Query windows include
`from` and exclude `to`, default to 30 days, and cover at most 366 days.
Environment filters refer to the environment stored on each report.
Headline cards default to the product's configured environment set. Choosing
an environment explicitly overrides that set for the request.

- **Reporting installations** counts distinct, non-excluded identities with
  telemetry during the trailing 7 or 30 days as of the window end. Daily
  unique counts are never added to derive a longer total. Trend points each
  count an independent rolling 7-day window. Feedback contributes no reports.
- **Newly reporting** counts identities whose first-ever telemetry was in the
  selected window, if that observation is retained and matches the filters.
- **No longer reporting** counts previously reporting identities whose last
  matching report was in the interval immediately preceding the configured
  inactivity window. Identity exclusion applies to historical results.
- **Version adoption** uses the latest eligible in-window report per identity.
  These statistics measure reporting installations. Losing a report does
  not establish an uninstall, and unobserved installations are absent.

Numeric and boolean metrics are discovered without a schema change. Categories
need a configured allowlist. Missing points, disabled/type-mismatched values and
disallowed categories do not contribute. Numeric types are stored as SQLite
REAL. Each chart bucket applies the metric's configured aggregation within the
bucket. Distribution uses the latest available observation per installation,
with categorical/boolean groups or up to ten numeric buckets.

| Aggregation | Meaning |
|---|---|
| Latest | Latest valid received observation across matching installations |
| Sum | Sum of each installation's latest in-window value |
| Average | Mean of each installation's latest in-window value |
| Percentage | 100 × fraction of installations with a latest value of true, among installations with an observed boolean value |
| Counter delta | Sum of comparable nonnegative observed differences, attributed to the later observation |

Counter deltas compare consecutive observations for the same installation,
environment and metric. A predecessor up to 31 days before the window can
establish a baseline. Session changes establish a new baseline unless persistent counter
semantics are enabled. A decrease or negative counter is treated as a reset
with an unknown increment. There is no estimate for missing observations or
activity before the baseline. No comparable interval yields a missing result.
Error series use the same conservative rules with an additional baseline at
version changes. Affected installations have a positive measured increment
in the window. Large histories with over 100,000 matching observations
require narrower bounds or a single error code.

Different replicas sharing a key are counted as one installation. Their
counters can interleave and are unsuitable for deriving replica totals.
Raw history removed by retention or capacity pruning cannot be reconstructed.
