---
name: QuollCall Admin
description: Private operator console for self-hosted product telemetry and feedback, set like a station timetable.
colors:
  ink: "#121417"
  ink-2: "#474c54"
  ink-3: "#696e76"
  field: "#8e939b"
  rule: "#dddcd6"
  sheet: "#ffffff"
  sheet-2: "#f3f3f0"
  timetable-yellow: "#f2c500"
  yellow-soft: "#fff3b8"
  route-blue: "#1f4ea8"
  blue-soft: "#e9eef8"
  signal-red: "#c22420"
  red-soft: "#fcebea"
  go-green: "#0b7a55"
typography:
  headline:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "2rem"
    fontWeight: 750
    lineHeight: 1.1
    letterSpacing: "-0.025em"
    fontVariation: "'wdth' 87.5"
  display:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "2.5rem"
    fontWeight: 650
    lineHeight: 1.1
    letterSpacing: "-0.02em"
    fontFeature: "'tnum'"
    fontVariation: "'wdth' 87.5"
  title:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "1.6rem"
    fontWeight: 750
    lineHeight: 1.2
    letterSpacing: "-0.02em"
    fontVariation: "'wdth' 87.5"
  section:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "1.125rem"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.01em"
  body:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: "'tnum'"
  label:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "0.8rem"
    fontWeight: 650
    lineHeight: 1.5
  stamp:
    fontFamily: "Archivo, Helvetica Neue, Arial, sans-serif"
    fontSize: "0.7rem"
    fontWeight: 700
    lineHeight: 1
    letterSpacing: "0.06em"
    fontVariation: "'wdth' 87.5"
rounded:
  sm: "2px"
spacing:
  xs: "0.35rem"
  sm: "0.75rem"
  md: "1.25rem"
  lg: "2.5rem"
  section: "2.75rem"
components:
  button-primary:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.sheet}"
    rounded: "{rounded.sm}"
    padding: "0.35rem 1rem"
    height: "2.35rem"
  button-primary-hover:
    backgroundColor: "#2c3036"
  button-quiet:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "0.35rem 1rem"
    height: "2.35rem"
  button-quiet-hover:
    backgroundColor: "{colors.sheet-2}"
  button-danger:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.signal-red}"
    rounded: "{rounded.sm}"
  button-danger-hover:
    backgroundColor: "{colors.red-soft}"
  button-small:
    padding: "0.15rem 0.65rem"
    height: "1.9rem"
  input:
    backgroundColor: "{colors.sheet}"
    textColor: "{colors.ink}"
    rounded: "{rounded.sm}"
    padding: "0.4rem 0.6rem"
    height: "2.35rem"
  shell-band:
    backgroundColor: "{colors.timetable-yellow}"
    textColor: "{colors.ink}"
  nav-current:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.timetable-yellow}"
    rounded: "{rounded.sm}"
    padding: "0.35rem 0.65rem"
  stamp:
    textColor: "{colors.ink-2}"
    typography: "{typography.stamp}"
    rounded: "{rounded.sm}"
    padding: "0.2rem 0.4rem"
  stamp-due:
    backgroundColor: "{colors.timetable-yellow}"
    textColor: "{colors.ink}"
  board-row-due:
    backgroundColor: "{colors.yellow-soft}"
    textColor: "{colors.ink}"
  side-panel:
    backgroundColor: "{colors.sheet-2}"
    padding: "1rem 1.1rem 1.15rem"
---

# Design System: QuollCall Admin

## Overview

**Creative North Star: "The Station Timetable"**

Every product reads like a printed departures board: a white sheet, black ink, fixed columns, and figures that line up because every numeral is tabular. Structure comes from rules, not containers. A heavy ink rule opens each block of information, light hairlines separate rows, and nothing floats on a shadow or sits in a card. The UI is dense and calm, built for an operator who checks in weekly, reads the board, and leaves.

Colour is signage. Yellow belongs to the shell band and to anything that needs the operator. Blue carries data and links. Red appears only when something is wrong or destructive. State is printed onto the row as an uppercase stamp. Things that end (revoked, archived, excluded) are cancelled where they stand rather than removed. The signature drawing is version adoption shown as a route line: stations from oldest to newest, sized by share, with the newest station filled blue.

**Key Characteristics:**
- White sheet, ink text, one yellow shell band closed by a 3px ink rule.
- Ruled tables and ruled stat rows; no cards, no shadows.
- Near-square corners (2px) on every control.
- One variable grotesk (Archivo), tabular figures everywhere, narrow width for figures and titles.
- Uppercase outlined status stamps; cancelled rows struck through in place.
- Charts in route blue on dashed grids; version adoption drawn as a route line.

## Colors

A signage palette: neutral ink on white, plus reserved signal colours that each mean exactly one thing.

### Primary
- **Timetable Yellow** (timetable-yellow): the shell band (wordmark, main nav, product tabs) and every "needs you" mark: the unread count badge, the New stamp, due rows on the board, text selection, and the one-time secret panel.
- **Needs-You Wash** (yellow-soft): fill for due board rows and the secret panel; it deepens to full yellow on hover.

### Secondary
- **Route Blue** (route-blue): links, chart lines and bars, the newest route station, the storage meter, focus outlines, the caret.
- **Route Wash** (blue-soft): the area under line charts.

### Tertiary
- **Signal Red** (signal-red): errors, blocked status, danger buttons, alerts, invalid fields, a full storage meter.
- **Alarm Wash** (red-soft): alert background and danger-button hover.
- **Go Green** (go-green): OK stamps only (Reporting, On). Never a fill.

### Neutral
- **Timetable Ink** (ink): text, all heavy rules, primary buttons, current nav and segment states.
- **Second Ink** (ink-2): labels, table headers, hints, metadata.
- **Faded Ink** (ink-3): axis labels, placeholders, cancelled and archived rows, idle board counts.
- **Field Grey** (field): 1px borders on inputs, filters and segments.
- **Hairline** (rule): row dividers, column gutters, dashed chart grid.
- **Sheet** (sheet): page background.
- **Proof Grey** (sheet-2): row hover, the side editing column, the open filter panel, disabled inputs, unit suffixes.

### Named Rules
**The Reserved Yellow Rule.** Yellow appears only in the shell band and on things that need the operator. A yellow mark always means "act on this". It is never decoration and never a chart colour.

**The One Meaning Rule.** Blue is data and navigation, red is error or danger, green is a healthy stamp. A colour never borrows another's job; even "high priority" is a neutral stamp, not red.

## Typography

**Font:** Archivo (variable, self-hosted as `/assets/archivo.woff2`, weights 100–900, widths 62–125%, OFL), falling back to Helvetica Neue and Arial.
**Mono:** ui-monospace, SF Mono, Menlo, Consolas. Used for slugs, fingerprints, codes, JSON and the one-time secret.

**Character:** One workmanlike grotesk, set like transit print. Large figures and titles drop to 87.5% width so they read as timetable figures. Every numeral is tabular so columns align.

### Hierarchy
- **Headline** (750, 2rem, 1.1, narrow): the product name inside the yellow band.
- **Display** (650, 2.5rem, 1.1, narrow): stat-row figures. Headline-metric columns use 1.9rem, as do small screens.
- **Title** (750, 1.6rem, narrow): page titles.
- **Section** (700, 1.125rem): h2 section heads. h3 is 650 at 1rem.
- **Body** (400, 15px, 1.5): everything else. Feedback messages run at 1.02rem/1.6 with a 70ch measure.
- **Label** (650, 0.8rem, ink-2): table headers. Field labels are 550 at 0.875rem.
- **Stamp** (700, 0.7rem, 0.06em tracking, uppercase, narrow): status stamps only.

### Named Rules
**The Tabular Figure Rule.** Tabular numerals are set at the root and re-asserted on form controls. Numbers right-align in tables (`.num`).

## Layout

The layout is a single centred column, up to 76rem wide with a 1.25rem gutter (0.75rem below 36rem). The shell band runs full-bleed. Sections sit 2.75rem apart, and toolbars sit 1.25rem above their content.

- **Overview:** a 2:1 split, with the trend chart on the left and the "Needs you" board on the right. Below it, version adoption runs full width, then the headline metrics in auto-fit columns divided by hairline gutters.
- **Detail pages:** facts on the left, with the editing form in a 17–22rem side column.
- **Forms:** auto-fill grids with columns of at least 14rem.
- **Below 60rem:** splits collapse to one column, and column gutters become row rules.
- **Below 36rem:** the band wraps and the product tabs scroll horizontally.
- **Overflow:** tables and the route line scroll inside their own frame.

**Information architecture:**
- **Products:** the home table, showing reporting in the last 7 days and unread feedback, plus a new-product form.
- **System:** tabs for Storage & Backups, Connectors, Product Defaults and Public Redirect. Shared connectors are listed in a ruled table with popups for adding or editing a destination.
- **API tokens.**
- **Per-product tabs:** Overview, Installations, Metrics, Errors, Feedback and Settings. Settings includes alert destinations.
- **Filters:** they collapse into a disclosure whose summary states the active window, such as "Last 30 days · all environments".

## Elevation & Depth

Fully flat; there are no shadows. Rule weight carries the hierarchy:

- **3px ink rule:** closes the shell band.
- **2px ink rule:** opens every data block (table headers, stat rows, sections, side panels, open filters, fieldset groups).
- **1px hairlines:** divide rows.

Proof Grey fills are the only tonal layer.

### Named Rules
**The Rule-Not-Card Rule.** A block of information begins with a 2px ink rule and ends with hairlines. It is never boxed, shadowed or given a rounded card.

## Shapes

- **Corners:** 2px on buttons, inputs, filters, segments, nav pills and stamps. Panels have no corners because they are only rules.
- **Chevrons:** drawn as CSS borders rotated 45°. There are no glyph icons.
- **Route stations:** circles with a 4px ink stroke on a 6px round-capped track. Radius grows with the square root of each version's share. A collapsed "N older" station uses a dashed stroke.

## Components

### Buttons
- **Shape:** 2px corners, 2.35rem minimum height, weight 600.
- **Primary:** ink fill with white text. Hover is #2c3036, and active presses down 1px. Colour changes take 150ms ease-out and are disabled under reduced motion.
- **Quiet:** white with an ink border; Proof Grey on hover.
- **Danger:** white with red text and a red border; Alarm Wash on hover. Placed at the far end of an action row.
- **Small:** 1.9rem tall, for inline row actions.

### Status Stamps
- **Default:** uppercase, with a 1.5px border in the current colour; Second Ink unless a variant applies.
- **OK:** green (Reporting, On).
- **Bad:** red (Blocked).
- **Off:** Faded Ink with a dashed border (Revoked, Archived, Excluded, Off).
- **Due:** solid yellow with ink text (New).
- **Cancelled rows:** text goes to Faded Ink and the first cell is struck through, but the row stays.

### Tables
- Full width with no outer padding at either end.
- Headers are Label type over a 2px ink rule. Rows are divided by 1px hairlines and turn Proof Grey on hover.
- A dense variant reduces padding to 0.4rem.
- Counts that need action render as a solid yellow `.due` badge.

### Inputs / Fields
- **Style:** 1px Field Grey border, 2px corners, white background, 2.35rem tall. Hover darkens the border to Second Ink.
- **Focus:** ink border plus a 2px blue outline.
- **Invalid:** red border, shown only after the user has interacted.
- **Disabled:** Proof Grey.
- **Units:** units attach as grey end caps ("days", "/ hour").
- **Groups:** fieldsets group under a 2px ink rule with a bold legend.
- **Inherited values:** on product settings, blank fields show the inherited system default as the placeholder.
- **Destination fields:** these show only for the selected type, using CSS `:has()`.

### Navigation
- **Shell:** a yellow band with the wordmark (800, narrow, 1.3rem). The current main-nav item is an ink pill with yellow text.
- **Product tabs:** capitalized words with a 3px underline. The current tab gets an ink underline and bold weight, overlapping the band's closing rule.
- **Segments (feedback status):** a joined bar where the current segment is solid ink. The inbox shows archived feedback alongside the rest, marked with a dashed Archived stamp and greyed text.
- **Feedback actions:** bulk actions sit in the toolbar beside the segments and follow the selected status. All offers Mark read and Archive, New offers Mark read, Read offers Mark unread and Archive, and Archived offers Unarchive. Each row's action column follows its own status the same way, and every action returns to the same filtered inbox.
- **Filters:** a disclosure with a CSS chevron. It is solid ink when a filter is active and opens into a Proof Grey panel.

### Needs-You Board
A ruled list:

- **Rows:** a 3.75rem narrow figure, a label and a right chevron.
- **Non-zero rows:** filled with Needs-You Wash, turning full yellow on hover.
- **Idle counts:** fade to Faded Ink.

### Charts
- **Canvas:** inline SVG in a 400×120 box stretched to its container (`preserveAspectRatio="none"`). Axis labels are HTML, so they never scale.
- **Grid:** dashed hairline gridlines and a 1.5px ink baseline.
- **Lines:** a 2.25px blue stroke over a Route Wash area, with invisible full-height hit columns that carry hover labels.
- **Bars:** solid blue, turning ink on hover.

### Route Line (signature)
Version adoption runs from oldest to newest station along a 6px ink track:

- **Labels:** each station shows its version above it, with the count and percentage below.
- **Newest version:** the station is filled blue.
- **More than eight versions:** the oldest collapse into a dashed "N older" station.

## Do's and Don'ts

### Do:
- **Do** open every data block with a 2px ink rule and separate rows with 1px hairlines.
- **Do** keep yellow for the shell band and needs-you marks only.
- **Do** use route blue for every chart mark, link and focus ring.
- **Do** print state as an uppercase stamp, and cancel ended items in place.
- **Do** set numbers in tabular figures, right-aligned in tables, and set big figures at 87.5% width.
- **Do** keep labels short and plain; the tab or heading already says where you are.

### Don't:
- **Don't** use cards, rounded containers or box-shadows.
- **Don't** use yellow as a chart colour, decoration or hover tint outside needs-you contexts.
- **Don't** use red for anything that is not an error, a blocked state or a destructive action.
- **Don't** hide revoked, archived or excluded items.
- **Don't** add icon fonts, glyph icons or a second typeface.
- **Don't** use inline `style` attributes (blocked by CSP); size things through SVG attributes or classes.
