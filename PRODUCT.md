# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

A solo developer-operator who self-hosts QuollCall for their own software products (Tiller, Mammoth Mail and others). They check the private admin dashboard occasionally (roughly weekly) on a desktop browser to see adoption and versions, and triage feedback as notification alerts arrive.

## Product Purpose

QuollCall collects opt-in installation telemetry and explicitly submitted feedback for self-hosted software. It runs as one Go binary in one container with SQLite. Success: the operator can tell in seconds whether a product is healthy and growing, and whether anything needs their attention.

## Positioning

Privacy-first, self-hosted telemetry for self-hosted software: opt-in only, no third parties, one container. It counts reporting installations rather than users, and never infers uninstalls from missing reports.

## Operating Context

- Private admin UI on a separate listener with an operator sign-in page.
- Per product: overview, installations, metrics, error counters, feedback inbox, settings (collection, retention, notification destinations).
- System-wide: product list, global defaults, storage and backups, admin API tokens.
- Notifications go out via webhook, ntfy, Mammoth Mail or Telegram; links in them point back into the admin.

## Capabilities and Constraints

- Server-rendered Go `html/template` pages with one embedded stylesheet; no JavaScript, no JS chart libraries. Charts are inline SVG generated server-side.
- Strict CSP; forms carry CSRF tokens; every route and form field is part of a tested contract.
- Times are UTC. Metrics and error codes are discovered from reports; headline metrics are operator-selected.
- Server is AGPL-3.0-only; new files carry SPDX headers.

## Brand Commitments

- Product name QuollCall. The quoll is a name pun only, with no visual obligation.
- Never reintroduce the former product name.

## Evidence on Hand

No screenshots, testimonials or marketing assets exist. The dashboard shows only the operator's real data.

## Product Principles

1. Answer "is it healthy and growing?" and "does anything need me?" with equal weight on arrival.
2. Calm and quiet: the tool disappears into the task; nothing decorative competes with the data.
3. Plain words, few of them. Labels name the thing; no explanatory filler.
4. Honest numbers: reporting installations, not users; show absence as absence.

## Accessibility & Inclusion

WCAG AA contrast, full keyboard operation, visible focus, no information conveyed by colour alone.
